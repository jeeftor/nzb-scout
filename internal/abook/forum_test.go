package abook

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestForumBoardsUsesSessionTokenAndReturnsOnlyBoardChoices(t *testing.T) {
	client := newHTTPClient()
	var calls int
	client.Transport = fixtureTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Scheme != "https" || r.URL.Host != "abook.link" || r.URL.RawQuery != "" {
			t.Fatal("unexpected forum request destination")
		}
		var body string
		switch calls {
		case 1:
			if r.Method != http.MethodPost || r.URL.Path != "/api/token" ||
				r.Header.Get("Authorization") != "" || r.Header.Get("Content-Type") != "application/json" {
				t.Fatal("unexpected session request")
			}
			var credentials map[string]string
			if err := json.NewDecoder(r.Body).Decode(&credentials); err != nil || len(credentials) != 2 ||
				credentials["identification"] != "fixture-user" || credentials["password"] != "fixture-password" {
				t.Fatal("unexpected login payload")
			}
			body = `{"token":"fixture-token"}`
		case 2:
			if r.Method != http.MethodGet || r.URL.Path != "/api/abook/boards" ||
				r.Header.Get("Authorization") != "Token fixture-token" {
				t.Fatal("unexpected board request")
			}
			body = `{"categories":[{"boards":[{"name":"Fiction","slug":"fiction","unread":3,
"children":[{"name":"Kids / Children","slug":"kids-children-12"}]},
{"name":"Kids / Children","slug":"kids-children-12"}]}]}`
		default:
			t.Fatal("unexpected extra forum request")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	boards, err := forumBoards(t.Context(), client, "fixture-user", "fixture-password")
	if err != nil || calls != 2 {
		t.Fatalf("forum requests = %d, error = %v", calls, err)
	}
	result, err := json.Marshal(boards)
	if err != nil || string(result) != `[{"name":"Fiction","slug":"fiction"},{"name":"Kids / Children","slug":"kids-children-12"}]` {
		t.Fatalf("unexpected board response: %s, %v", result, err)
	}
}

func TestForumBoardsStopsOnLoginRateLimit(t *testing.T) {
	client := newHTTPClient()
	client.Transport = fixtureTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/token" {
			t.Fatal("attempted to fetch boards without a token")
		}
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     http.Header{"Retry-After": {"30"}},
			Body:       http.NoBody,
		}, nil
	})
	var failure *Error
	_, err := forumBoards(t.Context(), client, "fixture-user", "fixture-password")
	if !errors.As(err, &failure) || failure.Status != http.StatusTooManyRequests || failure.RetryAfter != 30 {
		t.Fatalf("rate limit error = %v", err)
	}
}
