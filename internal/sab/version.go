package sab

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const maxVersionResponse = 4 << 10

// CheckVersion verifies that the endpoint serves the unauthenticated SABnzbd version API.
func (c *Client) CheckVersion(ctx context.Context) error {
	endpoint := c.endpoint
	// A selected address may be wrong, so the probe must never include a key.
	endpoint.RawQuery = (url.Values{"mode": {"version"}, "output": {"json"}}).Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return unreachable()
	}
	response, err := c.httpClient.Do(request)
	if err != nil {
		return unreachable()
	}
	defer response.Body.Close()

	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden:
		return &Error{Code: CodeRejected, Message: "SABnzbd refused the version request. Check the address and SABnzbd's host whitelist."}
	default:
		return &Error{Code: CodeUnreachable, Message: "The address did not return the SABnzbd version. Check the address and any reverse proxy."}
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxVersionResponse+1))
	var version struct {
		Version string `json:"version"`
	}
	if err != nil || len(body) > maxVersionResponse || json.Unmarshal(body, &version) != nil || strings.TrimSpace(version.Version) == "" {
		return &Error{Code: CodeUnreachable, Message: "The address did not return a valid SABnzbd version response."}
	}
	return nil
}
