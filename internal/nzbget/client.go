// Package nzbget submits NZB files to NZBGet and queries its queue and history
// through the JSON-RPC API (https://nzbget.com/documentation/api/).
package nzbget

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeeftor/nzb-scout/internal/download"
	"github.com/jeeftor/nzb-scout/internal/nzb"
)

const (
	categoriesTTL = 5 * time.Minute
	// The queue and history carry every item, so allow more than a config read needs.
	maxResponseBytes = 16 << 20
	passwordParam    = "*Unpack:Password"
)

var _ download.Client = (*Client)(nil)

// Client uses a single configured NZBGet instance.
type Client struct {
	endpoint   url.URL
	username   string
	password   string
	httpClient *http.Client

	categoriesMu sync.Mutex
	categories   []string
	categoriesAt time.Time
}

// New creates a client for an HTTP or HTTPS NZBGet URL, including any proxy path.
// Credentials travel only in the Authorization header, never in the URL.
// A client without a password reports CodeNotConfigured from authenticated methods.
func New(baseURL, username, password string, timeout time.Duration) (*Client, error) {
	endpoint, err := url.Parse(baseURL)
	if err != nil || endpoint.Hostname() == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
		endpoint.User != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" || timeout <= 0 {
		return nil, failure(download.CodeNotConfigured, "Configure a valid NZBGet HTTP URL and a positive timeout.")
	}
	return &Client{
		endpoint: *endpoint.JoinPath("jsonrpc"),
		username: username,
		password: password,
		httpClient: &http.Client{
			Timeout: timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// Kind identifies this client as NZBGet.
func (c *Client) Kind() download.Kind { return download.NZBGet }

// Configured reports whether authenticated NZBGet operations can be attempted.
func (c *Client) Configured() bool { return c != nil && c.password != "" }

type parameter struct {
	Name  string `json:"Name"`
	Value string `json:"Value"`
}

// Send uploads one NZB and returns the NZBID that NZBGet assigned to it.
func (c *Client) Send(ctx context.Context, contents []byte, options download.SendOptions) (string, error) {
	if !c.Configured() {
		return "", credentialsMissing()
	}
	parameters := []parameter{}
	if options.Password != "" {
		parameters = append(parameters, parameter{Name: passwordParam, Value: options.Password})
	}
	priority, paused := queuePriority(options.Priority)
	// JSON-RPC parameters are positional: filename, content, category, priority,
	// addToTop, addPaused, dupeKey, dupeScore, dupeMode, autoCategory, ppParameters.
	params := []any{
		nzb.SafeTitle(options.Name) + ".nzb", base64.StdEncoding.EncodeToString(contents), options.Category,
		priority, false, paused, "", 0, "SCORE", false, parameters,
	}

	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	})
	req, err := c.request(ctx, "append", params)
	if err != nil {
		return "", failure(download.CodeRejected, "Could not prepare the NZB upload.")
	}
	// Prevent the transport from replaying a non-idempotent upload.
	req.GetBody = nil
	resp, err := c.httpClient.Do(req)
	if err != nil {
		if connected.Load() {
			return "", sendUnknown()
		}
		return "", unreachable()
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 && resp.StatusCode < 500 {
		return "", statusRejected(resp.StatusCode)
	}
	answer, err := decodeResponse(resp.Body)
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", sendUnknown()
	}
	if answer.Error != nil {
		return "", c.rejected(answer.Error.Message, options.Password)
	}
	var id int
	if json.Unmarshal(answer.Result, &id) != nil {
		return "", sendUnknown()
	}
	if id <= 0 {
		return "", failure(download.CodeRejected, "NZBGet did not add the NZB. Check the NZBGet log.")
	}
	return strconv.Itoa(id), nil
}

// queuePriority translates nzb-scout's priority scale to NZBGet's.
func queuePriority(priority int) (value int, paused bool) {
	switch priority {
	case -2:
		return 0, true
	case -1:
		return -50, false
	case 1:
		return 50, false
	case 2:
		return 900, false
	default:
		return 0, false
	}
}

type option struct {
	Name  string `json:"Name"`
	Value string `json:"Value"`
}

// Categories lists NZBGet's configured categories, cached for five minutes.
func (c *Client) Categories(ctx context.Context) ([]string, error) {
	if !c.Configured() {
		return nil, credentialsMissing()
	}
	c.categoriesMu.Lock()
	if time.Since(c.categoriesAt) < categoriesTTL {
		categories := slices.Clone(c.categories)
		c.categoriesMu.Unlock()
		return categories, nil
	}
	c.categoriesMu.Unlock()

	categories, err := c.fetchCategories(ctx)
	if err != nil {
		return nil, err
	}

	c.categoriesMu.Lock()
	defer c.categoriesMu.Unlock()
	c.categories = categories
	c.categoriesAt = time.Now()
	return slices.Clone(categories), nil
}

// TestConnection verifies category access without using cached results. An
// add-only NZBGet user fails here because it cannot report queue status.
func (c *Client) TestConnection(ctx context.Context) error {
	_, err := c.fetchCategories(ctx)
	return err
}

func (c *Client) fetchCategories(ctx context.Context) ([]string, error) {
	// The config response holds every setting. Only category names are kept.
	var options []option
	if err := c.call(ctx, "config", nil, &options); err != nil {
		return nil, err
	}
	if len(options) == 0 {
		return nil, invalidResponse()
	}
	type category struct {
		index int
		name  string
	}
	var found []category
	for _, entry := range options {
		number, ok := strings.CutPrefix(entry.Name, "Category")
		if !ok {
			continue
		}
		number, ok = strings.CutSuffix(number, ".Name")
		index, err := strconv.Atoi(number)
		if !ok || err != nil || strings.TrimSpace(entry.Value) == "" {
			continue
		}
		found = append(found, category{index, entry.Value})
	}
	slices.SortFunc(found, func(a, b category) int { return a.index - b.index })
	categories := make([]string, 0, len(found))
	for _, entry := range found {
		categories = append(categories, entry.name)
	}
	return categories, nil
}

// CheckVersion verifies that the endpoint looks like NZBGet without sending credentials.
func (c *Client) CheckVersion(ctx context.Context) error {
	probe := &Client{endpoint: c.endpoint}
	req, err := probe.request(ctx, "version", nil)
	if err != nil {
		return unreachable()
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return unreachable()
	}
	defer resp.Body.Close()
	// NZBGet challenges unauthenticated RPC calls with its own realm.
	if resp.StatusCode == http.StatusUnauthorized &&
		strings.Contains(resp.Header.Get("WWW-Authenticate"), `realm="NZBGet"`) {
		return nil
	}
	if resp.StatusCode == http.StatusOK {
		answer, err := decodeResponse(resp.Body)
		var version string
		if err == nil && json.Unmarshal(answer.Result, &version) == nil && strings.TrimSpace(version) != "" &&
			strings.HasPrefix(strings.ToLower(resp.Header.Get("Server")), "nzbget") {
			return nil
		}
	}
	return failure(download.CodeUnreachable, "The address did not answer like NZBGet. Check the address and any reverse proxy.")
}

func (c *Client) request(ctx context.Context, method string, params []any) (*http.Request, error) {
	if params == nil {
		params = []any{}
	}
	body, err := json.Marshal(struct {
		Method string `json:"method"`
		Params []any  `json:"params"`
	}{method, params})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.password != "" {
		req.SetBasicAuth(c.username, c.password)
	}
	return req, nil
}

type rpcResponse struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func decodeResponse(reader io.Reader) (rpcResponse, error) {
	var answer rpcResponse
	data, err := io.ReadAll(io.LimitReader(reader, maxResponseBytes+1))
	if err != nil {
		return answer, err
	}
	if len(data) > maxResponseBytes {
		return answer, invalidResponse()
	}
	err = json.Unmarshal(data, &answer)
	return answer, err
}

// call performs a read-only RPC method and decodes its result.
func (c *Client) call(ctx context.Context, method string, params []any, result any) error {
	if !c.Configured() {
		return credentialsMissing()
	}
	req, err := c.request(ctx, method, params)
	if err != nil {
		return unreachable()
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return unreachable()
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 && resp.StatusCode < 500 {
		return statusRejected(resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return unreachable()
	}
	answer, err := decodeResponse(resp.Body)
	if err != nil {
		return invalidResponse()
	}
	if answer.Error != nil {
		return c.rejected(answer.Error.Message)
	}
	if json.Unmarshal(answer.Result, result) != nil {
		return invalidResponse()
	}
	return nil
}

func failure(code, message string) *download.Error {
	return &download.Error{Code: code, Message: message}
}

func credentialsMissing() *download.Error {
	return failure(download.CodeNotConfigured, "Configure the NZBGet username and password.")
}

func unreachable() *download.Error {
	return failure(download.CodeUnreachable, "Could not reach the NZBGet API.")
}

func invalidResponse() *download.Error {
	return failure(download.CodeUnreachable, "NZBGet returned an unreadable response.")
}

func sendUnknown() *download.Error {
	return failure(download.CodeSendUnknown, "NZBGet may have accepted the upload. Check its queue before sending again.")
}

func statusRejected(status int) *download.Error {
	return failure(download.CodeRejected, fmt.Sprintf("NZBGet rejected the request (HTTP %d).", status))
}

func (c *Client) rejected(detail string, secrets ...string) *download.Error {
	if detail == "" {
		return failure(download.CodeRejected, "NZBGet rejected the request.")
	}
	for _, secret := range append(secrets, c.password) {
		if secret != "" {
			detail = strings.ReplaceAll(detail, secret, "[redacted]")
		}
	}
	return failure(download.CodeRejected, fmt.Sprintf("NZBGet rejected the request (%s).", detail))
}
