package engines

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

func assertEngineFailure(t *testing.T, err error, code string, status int) {
	t.Helper()
	var failure *domain.EngineFailure
	if !errors.As(err, &failure) || failure.Code != code || failure.HTTPStatus != status {
		t.Fatalf("expected %s with HTTP status %d, got %v", code, status, err)
	}
}

func TestEngineHTTPDeadlineIsDetectable(t *testing.T) {
	index := NewNZBIndex("test")
	index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
		return nil, request.Context().Err()
	})
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	_, err := index.Search(ctx, domain.Query{Header: "private header"}, nil)
	assertEngineFailure(t, err, "timeout", 0)
	if !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "private") {
		t.Fatalf("expected a safe deadline error, got %v", err)
	}
}

func TestBinSearchFetchErrorRetainsStatusWithoutResponseBody(t *testing.T) {
	index := NewBinSearch("test")
	index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
		if request.Method != http.MethodGet || request.URL.Path != "/nzb" || request.URL.RawQuery != "fixture=on" {
			t.Fatalf("unexpected fetch request: %s %s", request.Method, request.URL)
		}
		return indexFixture(http.StatusForbidden, "private upstream rejection details"), nil
	})
	_, err := index.FetchNZB(t.Context(), domain.Result{Ref: "fixture"})
	assertEngineFailure(t, err, "http_status", http.StatusForbidden)
	if errors.Unwrap(err) != nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("unexpected exposed provider details: %v", err)
	}
}
