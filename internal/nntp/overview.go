package nntp

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Overview holds article metadata returned by an NNTP overview command.
type Overview struct {
	Number    int64
	Subject   string
	From      string
	MessageID string
	Date      time.Time
	Bytes     int64
}

type overviewMode int32

const (
	overviewUnknown overviewMode = iota
	overviewOver
	overviewXhdr
	overviewXover
	overviewUnsupported
)

var (
	errNoOverview        = errors.New("NNTP provider does not support overview commands")
	errUnsupportedMethod = errors.New("NNTP overview method is not supported")
	errBadRequest        = errors.New("NNTP overview probe rejected with status 400")
)

// commandName returns the single-request overview command for a mode.
func (m overviewMode) commandName() string {
	if m == overviewXover {
		return "XOVER"
	}
	return "OVER"
}

// unsupportedOverviewCode reports status codes that mean the server lacks the command.
func unsupportedOverviewCode(code int) bool {
	switch code {
	case 500, 501, 502:
		return true
	}
	return false
}

// OverviewMode names the detected overview command, or "" before detection.
func (p *Provider) OverviewMode() string {
	switch overviewMode(p.overview.Load()) {
	case overviewOver:
		return "over"
	case overviewXhdr:
		return "xhdr"
	case overviewXover:
		return "xover"
	}
	return ""
}

// ensureOverview returns the cached or first supported method that has not rejected this range.
// The probe uses a one-article range so detection stays cheap.
func (p *Provider) ensureOverview(s *Session, article int64, rejected map[overviewMode]bool) (overviewMode, error) {
	if mode := overviewMode(p.overview.Load()); mode != overviewUnknown && !rejected[mode] {
		if mode == overviewUnsupported {
			return 0, errNoOverview
		}
		return mode, nil
	}
	p.overviewMu.Lock()
	defer p.overviewMu.Unlock()
	if mode := overviewMode(p.overview.Load()); mode != overviewUnknown && !rejected[mode] {
		if mode == overviewUnsupported {
			return 0, errNoOverview
		}
		return mode, nil
	}
	sawBadRequest := false
	for _, mode := range []overviewMode{overviewOver, overviewXhdr, overviewXover} {
		if rejected[mode] {
			continue
		}
		supported, err := s.probeOverview(mode, article)
		switch {
		case errors.Is(err, errBadRequest):
			// RFC 3977 closes the connection after a 400, but some providers
			// answer 400 and stay usable. Try the next method; if the socket
			// did close, report the original rejection instead of the fallout.
			sawBadRequest = true
			continue
		case err != nil:
			if sawBadRequest {
				return 0, unexpected("overview", 400)
			}
			return 0, err
		}
		if supported {
			p.overview.Store(int32(mode))
			return mode, nil
		}
	}
	if len(rejected) == 0 {
		p.overview.Store(int32(overviewUnsupported))
	}
	return 0, errNoOverview
}

// probeOverview checks whether a method answers a one-article overview request.
func (s *Session) probeOverview(mode overviewMode, article int64) (bool, error) {
	if mode == overviewXhdr {
		return s.probeXhdr(article)
	}
	code, _, err := s.command(fmt.Sprintf("%s %d-%d", mode.commandName(), article, article))
	if err != nil {
		return false, err
	}
	switch {
	case code == 400:
		return false, errBadRequest
	case unsupportedOverviewCode(code):
		return false, nil
	case code == 224:
		return true, s.drainOverview()
	case code == 420 || code == 423:
		return true, nil
	default:
		return false, unexpected("overview", code)
	}
}

// probeXhdr checks XHDR support through the fields a row cannot do without.
func (s *Session) probeXhdr(article int64) (bool, error) {
	for _, field := range xhdrRequired {
		supported, err := s.probeXhdrField(field, article)
		if err != nil || !supported {
			return supported, err
		}
	}
	return true, nil
}

// probeXhdrField checks one XHDR field on a one-article range.
func (s *Session) probeXhdrField(field string, article int64) (bool, error) {
	code, _, err := s.command(fmt.Sprintf("XHDR %s %d-%d", field, article, article))
	if err != nil {
		return false, err
	}
	switch {
	case code == 400:
		return false, errBadRequest
	case unsupportedOverviewCode(code):
		return false, nil
	case code == 221 || code == 282:
		return true, s.drainOverview()
	case code == 430 || code == 420 || code == 423:
		return true, nil
	default:
		return false, unexpected("XHDR "+field, code)
	}
}

// drainOverview consumes a multiline overview response without parsing it.
func (s *Session) drainOverview() error {
	for {
		line, err := s.readLine()
		if err != nil {
			s.Close()
			return err
		}
		if line == "." {
			return nil
		}
	}
}

// Overview streams records with usable dates and message IDs in the inclusive range.
// The visitor may stop a scan by returning an error. The session then closes.
func (s *Session) Overview(first, last int64, visit func(Overview) error) error {
	if first <= 0 || last < first {
		return errors.New("invalid NNTP overview range")
	}
	if visit == nil {
		return errors.New("NNTP overview requires a visitor")
	}
	rejected := make(map[overviewMode]bool)
	visitedThrough := first - 1
	for {
		mode, err := s.provider.ensureOverview(s, first, rejected)
		if err != nil {
			return err
		}
		err = s.fetchOverview(first, last, mode, func(item Overview) error {
			if err := visit(item); err != nil {
				return err
			}
			visitedThrough = item.Number
			return nil
		})
		if !errors.Is(err, errUnsupportedMethod) {
			return err
		}
		s.provider.overview.CompareAndSwap(int32(mode), int32(overviewUnknown))
		rejected[mode] = true
		// XHDR can reject a later sub-batch after delivering earlier rows.
		first = visitedThrough + 1
	}
}

// fetchOverview reads one range with a known method.
func (s *Session) fetchOverview(first, last int64, mode overviewMode, visit func(Overview) error) error {
	if mode == overviewXhdr {
		return s.xhdrOverview(first, last, visit)
	}
	code, _, err := s.command(fmt.Sprintf("%s %d-%d", mode.commandName(), first, last))
	if err != nil {
		return err
	}
	if unsupportedOverviewCode(code) {
		return errUnsupportedMethod
	}
	switch code {
	case 420, 423:
		return nil
	case 224:
	default:
		return unexpected("overview", code)
	}
	previous := first - 1
	for {
		line, err := s.readLine()
		if err != nil {
			s.Close()
			return err
		}
		if line == "." {
			return nil
		}
		fields := strings.SplitN(line, "\t", 8)
		number, err := strconv.ParseUint(fields[0], 10, 63)
		if err != nil || int64(number) <= previous || int64(number) > last {
			s.Close()
			return errors.New("invalid NNTP overview article number")
		}
		previous = int64(number)
		// RFC 3977 allows empty fields and omitted trailing tabs. A bad header
		// does not invalidate the other articles in the overview response.
		item, ok := parseOverview(previous, fields)
		if !ok {
			continue
		}
		if err := visit(item); err != nil {
			s.Close()
			return err
		}
	}
}

// xhdrFields lists the header fields merged into each overview row.
var xhdrFields = []string{"subject", "from", "date", "message-id", "bytes"}

// xhdrRequired lists the fields a row cannot do without; the rest are best-effort.
var xhdrRequired = []string{"subject", "date", "message-id"}

// xhdrSubBatch bounds how many article positions one XHDR merge covers, keeping
// memory flat and letting a visitor stop a scan early.
const xhdrSubBatch = 1024

// xhdrOverview issues one XHDR request per field per sub-range and merges rows.
func (s *Session) xhdrOverview(first, last int64, visit func(Overview) error) error {
	for {
		end := first + min(last-first, xhdrSubBatch-1)
		if err := s.xhdrRange(first, end, visit); err != nil {
			return err
		}
		if end == last {
			return nil
		}
		first = end + 1
	}
}

// xhdrRange merges one bounded sub-range of per-field XHDR responses.
func (s *Session) xhdrRange(first, last int64, visit func(Overview) error) error {
	columns := make([]map[int64]string, len(xhdrFields))
	seen := make(map[int64]struct{})
	var numbers []int64
	for i, name := range xhdrFields {
		values, supported, err := s.xhdrField(name, first, last)
		if err != nil {
			return err
		}
		if !supported {
			if slices.Contains(xhdrRequired, name) {
				return errUnsupportedMethod
			}
			continue
		}
		columns[i] = values
		for number := range values {
			if _, ok := seen[number]; !ok {
				seen[number] = struct{}{}
				numbers = append(numbers, number)
			}
		}
	}
	slices.Sort(numbers)
	column := func(index int, number int64) string {
		if values := columns[index]; values != nil {
			return values[number]
		}
		return ""
	}
	for _, number := range numbers {
		// Match the overview field order: subject, from, date, message-id, then bytes at index 6.
		fields := []string{"", column(0, number), column(1, number), column(2, number), column(3, number), "", column(4, number), ""}
		item, ok := parseOverview(number, fields)
		if !ok {
			continue
		}
		if err := visit(item); err != nil {
			s.Close()
			return err
		}
	}
	return nil
}

// xhdrField returns one header field's values over an article range.
// supported is false when the server rejects the field command.
func (s *Session) xhdrField(name string, first, last int64) (map[int64]string, bool, error) {
	code, _, err := s.command(fmt.Sprintf("XHDR %s %d-%d", name, first, last))
	if err != nil {
		return nil, false, err
	}
	switch {
	case unsupportedOverviewCode(code):
		return nil, false, nil
	case code == 221 || code == 282:
	case code == 430 || code == 420 || code == 423:
		return map[int64]string{}, true, nil
	default:
		return nil, false, unexpected("XHDR "+name, code)
	}
	values := make(map[int64]string)
	previous := first - 1
	for {
		line, err := s.readLine()
		if err != nil {
			s.Close()
			return nil, false, err
		}
		if line == "." {
			return values, true, nil
		}
		if strings.TrimSpace(line) == "(none)" {
			continue
		}
		numberText, value, _ := strings.Cut(line, " ")
		value = strings.TrimLeft(value, " ")
		number, err := strconv.ParseInt(numberText, 10, 64)
		if err != nil || number <= previous || number > last {
			s.Close()
			return nil, false, errors.New("invalid NNTP overview article number")
		}
		previous = number
		values[number] = value
	}
}

// ProbeOverview verifies group selection and overview support, returning the method name.
func (p *Provider) ProbeOverview(ctx context.Context, group string) (string, error) {
	session, err := p.Open(ctx)
	if err != nil {
		return "", err
	}
	defer session.Close()
	first, last, err := session.Group(group)
	if err != nil {
		return "", err
	}
	if last == 0 {
		if mode := p.OverviewMode(); mode != "" {
			return mode, nil
		}
		return "", errors.New("NNTP group has no articles for an overview probe")
	}
	probeFirst := max(first, last-31)
	if err := session.Overview(probeFirst, last, func(Overview) error { return nil }); err != nil {
		return "", err
	}
	return p.OverviewMode(), nil
}

func parseOverview(number int64, fields []string) (Overview, bool) {
	if len(fields) < 5 {
		return Overview{}, false
	}
	date, err := mail.ParseDate(fields[3])
	if err != nil {
		return Overview{}, false
	}
	id := fields[4]
	if strings.HasPrefix(id, "<") && strings.HasSuffix(id, ">") {
		id = id[1 : len(id)-1]
	}
	if !validMessageID(id) {
		return Overview{}, false
	}
	var size int64
	if len(fields) > 6 {
		if bytes, err := strconv.ParseUint(fields[6], 10, 63); err == nil {
			size = int64(bytes)
		}
	}
	return Overview{
		Number: number, Subject: fields[1], From: fields[2], Date: date.UTC(), MessageID: id, Bytes: size,
	}, true
}
