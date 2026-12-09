// Package nntp implements the NNTP commands used for search and completeness.
package nntp

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
)

const (
	commandTimeout = 30 * time.Second
	lineLimit      = 64 * 1024
)

// dialTimeout bounds one connect attempt. Tests shrink it.
var dialTimeout = 15 * time.Second

var groupName = regexp.MustCompile(`^[A-Za-z0-9_+-]+(\.[A-Za-z0-9_+-]+)*$`)

// ErrNoGroup indicates that a server does not carry the requested newsgroup.
var ErrNoGroup = errors.New("NNTP newsgroup was not found")

// ErrInvalidGroup indicates that a name cannot be sent in a GROUP command.
var ErrInvalidGroup = errors.New("invalid NNTP newsgroup")

// Provider shares a connection limit across all operations against a server.
type Provider struct {
	config     config.Provider
	slots      chan struct{}
	overview   atomic.Int32
	overviewMu sync.Mutex
}

// New creates a provider without making a network connection.
func New(settings config.Provider) *Provider {
	return &Provider{config: settings, slots: make(chan struct{}, max(1, settings.Connections))}
}

// ConnectionLimit gives the maximum number of simultaneous sessions.
func (p *Provider) ConnectionLimit() int {
	return cap(p.slots)
}

// Open acquires a connection slot and opens an authenticated session tied to ctx.
// The caller must close the session after use to release the slot.
func (p *Provider) Open(ctx context.Context) (*Session, error) {
	if p.config.DisabledReason != "" || p.config.Host == "" || p.config.Username == "" || p.config.Password == "" {
		return nil, errors.New("NNTP provider is disabled")
	}
	if !validCredential(p.config.Username, false) || !validCredential(p.config.Password, true) {
		return nil, errors.New("invalid NNTP credentials")
	}
	select {
	case p.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, fmt.Errorf("waiting for an NNTP connection: %w", ctx.Err())
	}
	conn, err := p.dial(ctx)
	if err != nil {
		<-p.slots
		return nil, err
	}
	rawConn := conn
	if secure, ok := conn.(*tls.Conn); ok {
		// Closing the socket also interrupts TLS reads without waiting to send a TLS alert.
		rawConn = secure.NetConn()
	}
	session := &Session{
		provider: p,
		ctx:      ctx,
		conn:     conn,
		reader:   bufio.NewReaderSize(conn, lineLimit),
		shutdown: rawConn.Close,
		stop:     context.AfterFunc(ctx, func() { _ = rawConn.Close() }),
	}
	if err := session.authenticate(p.config.Username, p.config.Password); err != nil {
		session.Close()
		return nil, err
	}
	return session, nil
}

func (p *Provider) dial(ctx context.Context) (net.Conn, error) {
	dialCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	host := strings.TrimSuffix(strings.TrimPrefix(p.config.Host, "["), "]")
	address := net.JoinHostPort(host, strconv.Itoa(p.config.Port))
	dialer := &net.Dialer{}
	if p.config.TLS {
		dialer := &tls.Dialer{
			NetDialer: dialer,
			Config:    &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host},
		}
		conn, err := dialer.DialContext(dialCtx, "tcp", address)
		if err != nil {
			return nil, dialConnectionError(ctx, dialCtx, "could not establish a verified NNTP TLS connection")
		}
		return conn, nil
	}
	conn, err := dialer.DialContext(dialCtx, "tcp", address)
	if err != nil {
		return nil, dialConnectionError(ctx, dialCtx, "could not establish an NNTP connection")
	}
	return conn, nil
}

// dialConnectionError classifies a failed connect. Caller cancellation stays
// permanent, while the dial deadline expiring is transient: the connection may
// succeed on a fresh session within a caller's retry budget.
func dialConnectionError(caller, dial context.Context, message string) error {
	if err := caller.Err(); err != nil {
		return fmt.Errorf("%s: %w", message, err)
	}
	if errors.Is(dial.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%w: %s: %w", ErrTransient, message, context.DeadlineExceeded)
	}
	return transient(message)
}

// Test verifies that the provider accepts a connection and its configured credentials.
func (p *Provider) Test(ctx context.Context) error {
	session, err := p.Open(ctx)
	if err != nil {
		return err
	}
	session.Close()
	return nil
}

// Session carries commands sequentially over one authenticated connection.
type Session struct {
	provider *Provider
	ctx      context.Context
	conn     net.Conn
	reader   *bufio.Reader
	shutdown func() error
	stop     func() bool
	closed   sync.Once
}

// Close closes the connection and releases its provider slot.
func (s *Session) Close() {
	s.closed.Do(func() {
		s.stop()
		_ = s.shutdown()
		<-s.provider.slots
	})
}

func (s *Session) authenticate(username, password string) error {
	if err := s.setDeadline(); err != nil {
		return err
	}
	code, _, err := s.status()
	if err != nil {
		return err
	}
	if code != 200 && code != 201 {
		return unexpected("greeting", code)
	}
	code, _, err = s.command("AUTHINFO USER " + username)
	if err != nil {
		return err
	}
	if code == 381 {
		code, _, err = s.command("AUTHINFO PASS " + password)
		if err != nil {
			return err
		}
	}
	if code != 281 {
		return unexpected("authentication", code)
	}
	return nil
}

type groupBounds struct {
	first     int64
	last      int64
	estimated int64
}

// Group selects a newsgroup and returns its article bounds, or two zeroes if empty.
func (s *Session) Group(name string) (first, last int64, err error) {
	bounds, err := s.group(name)
	return bounds.first, bounds.last, err
}

func (s *Session) group(name string) (groupBounds, error) {
	if len(name) > 497 || !groupName.MatchString(name) {
		return groupBounds{}, ErrInvalidGroup
	}
	code, payload, err := s.command("GROUP " + name)
	if err != nil {
		return groupBounds{}, err
	}
	switch code {
	case 411:
		return groupBounds{}, ErrNoGroup
	case 211:
	default:
		return groupBounds{}, unexpected("GROUP", code)
	}
	fields := strings.Fields(payload)
	if len(fields) < 4 {
		return groupBounds{}, errors.New("invalid NNTP GROUP bounds")
	}
	count, countErr := strconv.ParseInt(fields[0], 10, 64)
	first, firstErr := strconv.ParseInt(fields[1], 10, 64)
	last, lastErr := strconv.ParseInt(fields[2], 10, 64)
	if countErr != nil || firstErr != nil || lastErr != nil || count < 0 || first < 0 || last < 0 {
		return groupBounds{}, errors.New("invalid NNTP GROUP bounds")
	}
	if count == 0 || first > last {
		return groupBounds{}, nil
	}
	if first == 0 {
		return groupBounds{}, errors.New("invalid NNTP GROUP bounds")
	}
	return groupBounds{first: first, last: last, estimated: count}, nil
}

// Stat reports whether an article exists by its bare message ID.
func (s *Session) Stat(id string) (bool, error) {
	if !validMessageID(id) {
		return false, errors.New("invalid NNTP message ID")
	}
	code, _, err := s.command("STAT <" + id + ">")
	if err != nil {
		return false, err
	}
	switch code {
	case 223:
		return true, nil
	case 430:
		return false, nil
	default:
		return false, unexpected("STAT", code)
	}
}

func (s *Session) command(command string) (int, string, error) {
	if err := s.setDeadline(); err != nil {
		return 0, "", err
	}
	if _, err := s.conn.Write([]byte(command + "\r\n")); err != nil {
		return 0, "", connectionError(s.ctx, "could not send NNTP command")
	}
	return s.status()
}

func (s *Session) setDeadline() error {
	if err := s.ctx.Err(); err != nil {
		return fmt.Errorf("NNTP connection interrupted: %w", err)
	}
	deadline := time.Now().Add(commandTimeout)
	if limit, ok := s.ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	if err := s.conn.SetDeadline(deadline); err != nil {
		return connectionError(s.ctx, "could not set NNTP command deadline")
	}
	return nil
}

func (s *Session) status() (int, string, error) {
	line, err := s.readLine()
	if err != nil {
		return 0, "", err
	}
	codeText, payload, _ := strings.Cut(line, " ")
	code, err := strconv.Atoi(codeText)
	if len(codeText) != 3 || err != nil || code < 100 || code > 599 {
		return 0, "", errors.New("invalid NNTP response status")
	}
	return code, payload, nil
}

func (s *Session) readLine() (string, error) {
	line, err := s.reader.ReadSlice('\n')
	if err == bufio.ErrBufferFull {
		return "", errors.New("NNTP response line exceeds the size limit")
	}
	if err != nil {
		return "", connectionError(s.ctx, "could not read NNTP response")
	}
	return strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r"), nil
}

// ErrTransient marks NNTP failures that may succeed on a fresh session, such as
// dropped connections, read timeouts, and server-side errors. Callers can retry
// these; other errors (cancellation, local faults, permanent responses) are not
// wrapped and fail fast.
var ErrTransient = errors.New("transient NNTP error")

func transient(message string) error {
	return fmt.Errorf("%w: %s", ErrTransient, message)
}

func IsTransient(err error) bool {
	return errors.Is(err, ErrTransient)
}

func unexpected(operation string, code int) error {
	// Response text can contain query data or credentials echoed by the server.
	message := fmt.Sprintf("unexpected NNTP %s response (%d)", operation, code)
	// NNTP 4xx answers are permanent for the request; 5xx and 423 are worth a retry.
	if code >= 500 || code == 423 {
		return transient(message)
	}
	return errors.New(message)
}

func connectionError(ctx context.Context, message string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%s: %w", message, err)
	}
	if deadline, ok := ctx.Deadline(); ok && !deadline.After(time.Now()) {
		return fmt.Errorf("%s: %w", message, context.DeadlineExceeded)
	}
	return transient(message)
}

func validCredential(value string, allowSpace bool) bool {
	if len(value) > 496 {
		return false
	}
	for _, char := range []byte(value) {
		if char < ' ' || char == 127 || (!allowSpace && char == ' ') {
			return false
		}
	}
	return true
}

func validMessageID(value string) bool {
	if len(value) == 0 || len(value) > 248 {
		return false
	}
	for _, char := range []byte(value) {
		if char < '!' || char > '~' || char == '<' || char == '>' {
			return false
		}
	}
	return true
}
