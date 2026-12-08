package abook

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type fixtureTransport func(*http.Request) (*http.Response, error)

func (send fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return send(r) }

func TestCatalogueRequestAndAllowlistedReply(t *testing.T) {
	c := New("fixture-key")
	c.http.Transport = fixtureTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.Scheme != "https" || r.URL.Host != "abook.link" ||
			r.Header.Get("Authorization") != "Bearer fixture-key" || r.URL.Query().Has("apikey") {
			t.Fatal("incorrect authenticated request")
		}
		var body string
		switch r.URL.Path {
		case "/api/abook/v1/capabilities":
			body = `{"accountId":456,"scopes":["catalogue:read"]}`
		case "/api/abook/v1/books":
			if r.URL.Query().Get("title") != "Glass & Moon" || r.URL.Query().Get("before") != "opaque+" || r.URL.Query().Get("limit") != "20" {
				t.Fatalf("unexpected upstream filters: %v", r.URL.Query())
			}
			body = `{"items":[{"id":123,"url":"https://abook.link/d/123-glass-moon","subject":"Glass & Moon",
"searchString":"should-never-relay","password":"should-never-relay","book":{"title":"Glass & Moon","narrator":null,"year":2025}}],"nextBefore":122}`
		default:
			t.Fatal("incorrect catalogue route")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	if _, err := c.Key(t.Context()); err != nil {
		t.Fatal(err)
	}
	page, err := c.Books(t.Context(), url.Values{"title": {"Glass & Moon"}, "before": {"opaque+"}})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "123" ||
		page.Items[0].Book.Year != "2025" || page.NextBefore == nil || *page.NextBefore != "122" {
		t.Fatalf("page = %+v, error = %v", page, err)
	}
	body, err := json.Marshal(page)
	if err != nil || strings.Contains(string(body), "should-never-relay") {
		t.Fatal("unexpected catalogue response fields")
	}
}

func TestCatalogueRejectsRedirectsAndUnsafeLinks(t *testing.T) {
	c := New("fixture-key")
	c.http.Transport = fixtureTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "abook.link" {
			t.Fatal("followed a catalogue redirect")
		}
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {"https://elsewhere.test/"}}, Body: http.NoBody}, nil
	})
	if _, err := c.Key(t.Context()); err == nil {
		t.Fatal("accepted a redirect")
	}
	for _, value := range []string{
		"http://abook.link/d/1", "https://abook.link@elsewhere.test/d/1",
		"https://abook.link/d/1-foo?password=fixture", "https://abook.link/d/1%2f2",
		"https://abook.link/settings",
	} {
		if safeDiscussion(value) {
			t.Errorf("accepted unsafe link %q", value)
		}
	}
}

func TestCatalogueHandlesScopeAndRateLimit(t *testing.T) {
	c := New("fixture-key")
	c.http.Transport = fixtureTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/abook/v1/capabilities" {
			body := io.NopCloser(strings.NewReader(`{"scopes":["releases:publish"]}`))
			return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
		}
		return &http.Response{StatusCode: http.StatusTooManyRequests, Body: http.NoBody, Header: http.Header{"Retry-After": {"5"}}}, nil
	})
	var failure *Error
	if _, err := c.Key(t.Context()); !errors.As(err, &failure) || failure.Status != http.StatusForbidden {
		t.Fatalf("missing scope error = %v", err)
	}
	if _, err := c.Books(t.Context(), url.Values{}); !errors.As(err, &failure) || failure.Status != http.StatusTooManyRequests || failure.RetryAfter != 5 {
		t.Fatalf("rate limit error = %v", err)
	}
}
