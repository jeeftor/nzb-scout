// Package abook reads release metadata from the abook.link developer API.
package abook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const origin = "https://abook.link"
const maxBody = 1 << 20

var (
	discussionPath = regexp.MustCompile(`^/d/[0-9]+(?:-[^/]+)?(?:/[0-9]+)?/?$`)
	integerToken   = regexp.MustCompile(`^[0-9]+$`)
)

// Client reads the catalogue using a server-side developer key.
type Client struct {
	key  string
	http *http.Client
}

// New creates a bounded HTTPS client. An empty key disables it.
func New(key string) *Client {
	if key == "" {
		return nil
	}
	return &Client{key: key, http: newHTTPClient()}
}

func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Error contains only diagnostic fields safe to relay to Scout's UI.
type Error struct {
	Status     int
	RetryAfter int
}

func (e *Error) Error() string { return "abook.link catalogue request failed" }

// Capabilities contains the current developer key scopes.
type Capabilities struct {
	Scopes []string `json:"scopes"`
}

// Key checks the developer key and its catalogue permission.
func (c *Client) Key(ctx context.Context) (Capabilities, error) {
	var caps Capabilities
	if err := c.get(ctx, "/capabilities", nil, &caps); err != nil {
		return caps, err
	}
	for _, scope := range caps.Scopes {
		if scope == "catalogue:read" {
			return caps, nil
		}
	}
	return Capabilities{}, &Error{Status: http.StatusForbidden}
}

// Token accepts a JSON string or a nonnegative integer from the upstream API.
type Token string

// UnmarshalJSON decodes a catalogue ID, cursor, or year.
func (t *Token) UnmarshalJSON(raw []byte) error {
	if string(raw) == "null" {
		*t = ""
		return nil
	}
	if len(raw) > 0 && raw[0] == '"' {
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return err
		}
		*t = Token(value)
		return nil
	}
	if integerToken.Match(raw) {
		*t = Token(raw)
		return nil
	}
	return errors.New("invalid catalogue token")
}

// Board identifies the parent or child release board.
type Board struct {
	Name  string `json:"name,omitempty"`
	Slug  string `json:"slug,omitempty"`
	Child *Board `json:"child,omitempty"`
}

// Book contains the metadata used in the catalogue results.
type Book struct {
	Title    string `json:"title,omitempty"`
	Author   string `json:"author,omitempty"`
	Narrator string `json:"narrator,omitempty"`
	Series   string `json:"series,omitempty"`
	Year     Token  `json:"year,omitempty"`
}

// Release is the allowlisted display data for one catalogue result.
type Release struct {
	ID        Token  `json:"id"`
	URL       string `json:"url"`
	Subject   string `json:"subject"`
	CreatedAt string `json:"createdAt,omitempty"`
	Board     *Board `json:"board,omitempty"`
	Book      *Book  `json:"book,omitempty"`
}

// Page contains one page in upstream order and its opaque pagination cursor.
type Page struct {
	Items      []Release `json:"items"`
	NextBefore *Token    `json:"nextBefore"`
}

// Books requests one page of catalogue results.
func (c *Client) Books(ctx context.Context, query url.Values) (Page, error) {
	var page Page
	query.Set("limit", "20")
	if err := c.get(ctx, "/books", query, &page); err != nil {
		return page, err
	}
	if page.Items == nil || len(page.Items) > 20 {
		return Page{}, &Error{Status: http.StatusBadGateway}
	}
	for _, item := range page.Items {
		if item.ID == "" || !safeDiscussion(item.URL) {
			return Page{}, &Error{Status: http.StatusBadGateway}
		}
	}
	return page, nil
}

func safeDiscussion(value string) bool {
	link, err := url.Parse(value)
	return err == nil && link.Scheme == "https" && link.Host == "abook.link" && link.User == nil &&
		link.RawQuery == "" && !link.ForceQuery && link.Fragment == "" && !strings.ContainsRune(link.Path, '\\') && path.Clean(link.Path) == strings.TrimSuffix(link.Path, "/") &&
		discussionPath.MatchString(link.Path) && link.RawPath == ""
}

func (c *Client) get(ctx context.Context, route string, query url.Values, target any) error {
	endpoint := origin + "/api/abook/v1" + route
	if encoded := query.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return &Error{Status: http.StatusBadGateway}
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	return requestJSON(c.http, req, target)
}

func requestJSON(client *http.Client, req *http.Request, target any) error {
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return &Error{Status: http.StatusBadGateway}
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return &Error{Status: res.StatusCode, RetryAfter: retrySeconds(res.Header.Get("Retry-After"))}
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil || len(body) > maxBody || json.Unmarshal(body, target) != nil {
		return &Error{Status: http.StatusBadGateway}
	}
	return nil
}

func retrySeconds(value string) int {
	if seconds, err := strconv.Atoi(value); err == nil && seconds >= 0 {
		return seconds
	}
	if until, err := http.ParseTime(value); err == nil && until.After(time.Now()) {
		return int(time.Until(until).Round(time.Second) / time.Second)
	}
	return 0
}
