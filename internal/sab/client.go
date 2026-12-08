// Package sab submits NZB files to SABnzbd and queries its queue and history.
package sab

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeeftor/nzb-scout/internal/nzb"
)

const (
	// CodeRejected identifies a definite rejection by SABnzbd.
	CodeRejected = "sab_rejected"
	// CodeUnreachable identifies a failed status request or an upload that could not connect.
	CodeUnreachable = "sab_unreachable"
	// CodeSendUnknown identifies an upload that may have been accepted by SABnzbd.
	CodeSendUnknown = "sab_send_unknown"
	// CodeNotConfigured identifies unavailable connection settings or credentials.
	CodeNotConfigured = "sab_not_configured"
)

const (
	categoriesTTL    = 5 * time.Minute
	maxResponseBytes = 1 << 20
)

// Error describes a SABnzbd failure in a form safe for clients and logs.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

// Client uses a single configured SABnzbd instance.
type Client struct {
	endpoint   url.URL
	apiKey     string
	httpClient *http.Client

	categoriesMu sync.Mutex
	categories   []string
	categoriesAt time.Time
}

// New creates a client for an HTTP or HTTPS SABnzbd URL, including any proxy path.
// A client with an empty key reports CodeNotConfigured from authenticated methods.
func New(baseURL, apiKey string, timeout time.Duration) (*Client, error) {
	endpoint, err := url.Parse(baseURL)
	if err != nil || endpoint.Hostname() == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
		endpoint.User != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" || timeout <= 0 {
		return nil, &Error{CodeNotConfigured, "Configure a valid SABnzbd HTTP URL and a positive timeout."}
	}
	return &Client{
		endpoint: *endpoint.JoinPath("api"),
		apiKey:   apiKey,
		httpClient: &http.Client{
			Timeout: timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// Configured reports whether authenticated SABnzbd operations can be attempted.
func (c *Client) Configured() bool {
	return c != nil && c.apiKey != ""
}

// SendOptions sets the SABnzbd job title, optional credentials and category, and priority.
// Use priority -2 to add the job in a paused state.
type SendOptions struct {
	Name     string
	Password string
	Category string
	Priority int
}

// Send uploads one NZB and returns its first confirmed SABnzbd job ID.
func (c *Client) Send(ctx context.Context, contents []byte, options SendOptions) (string, error) {
	if !c.Configured() {
		return "", keyMissing()
	}
	name := nzb.SafeTitle(options.Name)
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	fields := []struct{ name, value string }{
		{"mode", "addfile"},
		{"nzbname", name},
		{"priority", strconv.Itoa(options.Priority)},
	}
	if options.Password != "" {
		fields = append(fields, struct{ name, value string }{"password", options.Password})
	}
	if options.Category != "" {
		fields = append(fields, struct{ name, value string }{"cat", options.Category})
	}
	for _, field := range fields {
		if err := form.WriteField(field.name, field.value); err != nil {
			return "", invalidUpload()
		}
	}
	file, err := form.CreateFormFile("name", name+".nzb")
	if err != nil {
		return "", invalidUpload()
	}
	if _, err := file.Write(contents); err != nil {
		return "", invalidUpload()
	}
	if err := form.Close(); err != nil {
		return "", invalidUpload()
	}

	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.requestURL(nil), &body)
	if err != nil {
		return "", invalidUpload()
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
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
	answer, err := decodeResponse(resp.Body)
	if resp.StatusCode >= 400 && resp.StatusCode < 500 {
		return "", c.rejected(resp.StatusCode, answer.Error, options.Password)
	}
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", sendUnknown()
	}
	if answer.Status != nil && *answer.Status && len(answer.NzoIDs) > 0 && strings.TrimSpace(answer.NzoIDs[0]) != "" {
		return answer.NzoIDs[0], nil
	}
	if answer.Error != "" || (answer.Status != nil && !*answer.Status) {
		return "", c.rejected(resp.StatusCode, answer.Error, options.Password)
	}
	return "", sendUnknown()
}

// Categories lists SABnzbd's available categories, cached for five minutes.
func (c *Client) Categories(ctx context.Context) ([]string, error) {
	if !c.Configured() {
		return nil, keyMissing()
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
	c.categories = categories
	c.categoriesAt = time.Now()
	result := slices.Clone(c.categories)
	c.categoriesMu.Unlock()
	return result, nil
}

// TestConnection verifies category access without using cached results.
func (c *Client) TestConnection(ctx context.Context) error {
	_, err := c.fetchCategories(ctx)
	return err
}

func (c *Client) fetchCategories(ctx context.Context) ([]string, error) {
	answer, err := c.get(ctx, url.Values{"mode": {"get_cats"}})
	if err != nil {
		return nil, err
	}
	if answer.Categories == nil {
		return nil, invalidResponse()
	}
	return answer.Categories, nil
}

func (c *Client) get(ctx context.Context, query url.Values) (response, error) {
	if !c.Configured() {
		return response{}, keyMissing()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.requestURL(query), nil)
	if err != nil {
		return response{}, unreachable()
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return response{}, unreachable()
	}
	defer resp.Body.Close()
	answer, err := decodeResponse(resp.Body)
	if resp.StatusCode >= 400 && resp.StatusCode < 500 {
		return response{}, c.rejected(resp.StatusCode, answer.Error)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return response{}, unreachable()
	}
	if err != nil {
		return response{}, invalidResponse()
	}
	if answer.Error != "" || (answer.Status != nil && !*answer.Status) {
		return response{}, c.rejected(resp.StatusCode, answer.Error)
	}
	return answer, nil
}

func (c *Client) requestURL(query url.Values) string {
	if query == nil {
		query = make(url.Values)
	}
	query.Set("output", "json")
	query.Set("apikey", c.apiKey)
	endpoint := c.endpoint
	endpoint.RawQuery = query.Encode()
	return endpoint.String()
}

type response struct {
	Status     *bool           `json:"status"`
	Error      string          `json:"error"`
	NzoIDs     []string        `json:"nzo_ids"`
	Categories []string        `json:"categories"`
	Queue      *listing        `json:"queue"`
	History    *listing        `json:"history"`
	Config     json.RawMessage `json:"config"`
}

func decodeResponse(reader io.Reader) (response, error) {
	data, err := io.ReadAll(io.LimitReader(reader, maxResponseBytes+1))
	if err != nil {
		return response{}, err
	}
	if len(data) > maxResponseBytes {
		return response{}, invalidResponse()
	}
	var answer response
	if err := json.Unmarshal(data, &answer); err != nil {
		return response{}, err
	}
	return answer, nil
}

func keyMissing() *Error {
	return &Error{CodeNotConfigured, "Configure the SABnzbd API key."}
}

func unreachable() *Error {
	return &Error{CodeUnreachable, "Could not reach the SABnzbd API."}
}

func invalidResponse() *Error {
	return &Error{CodeUnreachable, "SABnzbd returned an unreadable response."}
}

func invalidUpload() *Error {
	return &Error{CodeRejected, "Could not prepare the NZB upload."}
}

func sendUnknown() *Error {
	return &Error{CodeSendUnknown, "SABnzbd may have accepted the upload. Check its queue before sending again."}
}

func (c *Client) rejected(status int, detail string, secrets ...string) *Error {
	message := "SABnzbd rejected the request."
	if detail != "" {
		detail = redact(detail, append(secrets, c.apiKey)...)
		message = fmt.Sprintf("SABnzbd rejected the request (%s).", detail)
	} else if status >= 400 {
		message = fmt.Sprintf("SABnzbd rejected the request (HTTP %d).", status)
	}
	return &Error{CodeRejected, message}
}

func redact(detail string, secrets ...string) string {
	var replacements []string
	for _, secret := range secrets {
		if secret != "" {
			for _, spelling := range []string{url.QueryEscape(secret), url.PathEscape(secret), secret} {
				replacements = append(replacements, spelling, "[redacted]")
			}
		}
	}
	return strings.NewReplacer(replacements...).Replace(detail)
}
