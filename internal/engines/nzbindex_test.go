package engines

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

type fixtureTransport func(*http.Request) (*http.Response, error)

func (transport fixtureTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func indexFixture(status int, body string) *http.Response {
	return &http.Response{
		StatusCode:    status,
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

func TestNZBIndexSearchAndFetch(t *testing.T) {
	index := NewNZBIndex("nzb-scout/test")
	const searchFixture = `{
		"data": {"content": [
			{"id":"abc-123","name":"archive subject","poster":"fixture poster","posted":1720733190,"size":42,"fileCount":3,"complete":true,"groups":["example.group"]},
			{"id":"def-456","name":"second subject","complete":false}
		]},
		"error": false
	}`
	const downloadFixture = `<nzb><file subject="fixture"><groups><group>example.group</group></groups><segments><segment number="1">article@example.invalid</segment></segments></file></nzb>`
	index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Scheme != "https" || request.URL.Host != "nzbindex.com" {
			t.Fatalf("unexpected indexer URL %s", request.URL)
		}
		if request.Header.Get("User-Agent") != "nzb-scout/test" {
			t.Error("missing application user agent")
		}
		switch request.URL.Path {
		case "/api/search":
			query := request.URL.Query()
			if request.Header.Get("Accept") != "application/json" || query.Get("q") != "a + b & /" ||
				!reflect.DeepEqual(query["groups"], []string{"example.group", "example.second"}) || len(query) != 2 {
				t.Error("incorrect indexer search request")
			}
			return indexFixture(http.StatusOK, searchFixture), nil
		case "/api/download/abc-123.nzb":
			if request.Header.Get("Accept") != "application/x-nzb" || request.URL.RawQuery != "" {
				t.Error("incorrect indexer download request")
			}
			return indexFixture(http.StatusOK, downloadFixture), nil
		default:
			t.Errorf("unexpected request path %s", request.URL.Path)
			return indexFixture(http.StatusNotFound, ""), nil
		}
	})

	results, err := index.Search(t.Context(), domain.Query{
		Header:   "a + b & /",
		Password: "private-archive-password",
		Title:    "private-title",
		Groups:   []string{"example.group", "example.second"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2", len(results))
	}
	first := results[0]
	if first.Ref != "abc-123" || first.Subject != "archive subject" || first.Poster != "fixture poster" ||
		first.Size != 42 || first.Files != 3 || !first.PostedAt.Equal(time.Unix(1720733190, 0)) ||
		first.Complete == nil || *first.Complete != 100 ||
		!reflect.DeepEqual(first.Engines, []string{"nzbindex"}) || !reflect.DeepEqual(first.Groups, []string{"example.group"}) ||
		results[1].Ref != "def-456" || results[1].Complete != nil {
		t.Fatal("search result fields or order were incorrect")
	}
	data, err := index.FetchNZB(t.Context(), first)
	if err != nil || string(data) != downloadFixture {
		t.Fatalf("could not fetch the selected NZB: %v", err)
	}
	if _, err := index.FetchNZB(t.Context(), domain.Result{Ref: "../unsafe"}); err == nil {
		t.Fatal("unsafe collection ID was accepted")
	}
}

func TestNZBIndexFollowsPagination(t *testing.T) {
	index := NewNZBIndex("nzb-scout/test")
	var requests int
	index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
		requests++
		query := request.URL.Query()
		if request.URL.Path != "/api/search" || query.Get("q") != "fixture" || !reflect.DeepEqual(query["groups"], []string{"example.group"}) {
			t.Fatalf("unexpected search request: %s", request.URL)
		}
		page, numbered := query["page"]
		switch {
		case !numbered:
			return indexFixture(http.StatusOK, `{"data":{"content":[
				{"id":"first-page-a","name":"first"},{"id":"first-page-b","name":"second"}
			],"page":{"size":2,"number":0,"totalElements":3,"totalPages":2}},"error":false}`), nil
		case len(page) == 1 && page[0] == "1":
			return indexFixture(http.StatusOK, `{"data":{"content":[
				{"id":"second-page","name":"third"}
			],"page":{"size":2,"number":1,"totalElements":3,"totalPages":2}},"error":false}`), nil
		default:
			t.Fatalf("unexpected page parameters %v", page)
			return nil, errors.New("unexpected page")
		}
	})

	results, err := index.Search(t.Context(), domain.Query{Header: "fixture", Groups: []string{"example.group"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if requests != 2 || len(results) != 3 || results[0].Ref != "first-page-a" || results[1].Ref != "first-page-b" || results[2].Ref != "second-page" {
		t.Fatalf("pagination returned %d results in %d requests: %+v", len(results), requests, results)
	}
}

func TestNZBIndexProbesExactMaxResultsThenStops(t *testing.T) {
	index := NewNZBIndex("nzb-scout/test")
	var requests int
	index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
		requests++
		page, numbered := request.URL.Query()["page"]
		switch {
		case !numbered:
			return indexFixture(http.StatusOK, `{"data":{"content":[
				{"id":"first-page-a","name":"first"},{"id":"first-page-b","name":"second"}
			],"page":{"size":2,"number":0,"totalElements":3,"totalPages":2}},"error":false}`), nil
		case len(page) == 1 && page[0] == "1":
			return indexFixture(http.StatusOK, `{"data":{"content":[
				{"id":"second-page","name":"third"}
			],"page":{"size":2,"number":1,"totalElements":3,"totalPages":2}},"error":false}`), nil
		default:
			return nil, errors.New("unexpected page")
		}
	})

	results, err := index.Search(t.Context(), domain.Query{Header: "fixture", MaxResults: 2}, nil)
	if err != nil || requests != 2 || len(results) != 3 || results[2].Ref != "second-page" {
		t.Fatalf("limited pagination returned %d results in %d requests: %v", len(results), requests, err)
	}
}

func TestNZBIndexPaginationIsBounded(t *testing.T) {
	index := NewNZBIndex("nzb-scout/test")
	var requests int
	index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
		page := requests
		requests++
		return indexFixture(http.StatusOK, fmt.Sprintf(`{"data":{"content":[{"id":"fixture-%02d","name":"match"}],
			"page":{"size":1,"number":%d,"totalElements":1000,"totalPages":1000}},"error":false}`, page, page)), nil
	})

	results, err := index.Search(t.Context(), domain.Query{Header: "fixture"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if requests != maxIndexerPages || len(results) != maxIndexerPages {
		t.Fatalf("pagination made %d requests for %d results, want %d", requests, len(results), maxIndexerPages)
	}
}

func TestNZBIndexRejectsRedirectAndOversizedResponse(t *testing.T) {
	index := NewNZBIndex("nzb-scout/test")
	index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host != "nzbindex.com" {
			t.Error("followed redirect away from the indexer")
		}
		switch request.URL.Path {
		case "/redirect":
			response := indexFixture(http.StatusFound, "")
			response.Header = http.Header{"Location": {"https://example.invalid/redirected"}}
			return response, nil
		case "/large":
			return indexFixture(http.StatusOK, "01234"), nil
		case "/stream":
			response := indexFixture(http.StatusOK, "01234")
			response.ContentLength = -1
			return response, nil
		default:
			t.Fatalf("unexpected request %s", request.URL.Path)
			return nil, errors.New("unexpected request")
		}
	})
	_, err := index.get(t.Context(), "/redirect", "application/json", 4)
	assertEngineFailure(t, err, "redirect", http.StatusFound)
	for _, path := range []string{"/large", "/stream"} {
		_, err := index.get(t.Context(), path, "application/json", 4)
		assertEngineFailure(t, err, "response_too_large", 0)
	}
}

func TestNZBIndexDistinguishesMissAndProviderErrors(t *testing.T) {
	tests := []struct {
		name string
		body string
		fail bool
	}{
		{"empty results", `{"data":{"content":[]},"error":false}`, false},
		{"malformed response", `<html>fixture</html>`, true},
		{"missing result list", `{"data":{}}`, true},
		{"provider rejection", `{"error":true,"errorMessage":"private-archive-password"}`, true},
		{"invalid collection ID", `{"data":{"content":[{"id":"//example.invalid"}]}}`, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			index := NewNZBIndex("nzb-scout/test")
			index.client.Transport = fixtureTransport(func(*http.Request) (*http.Response, error) {
				return indexFixture(http.StatusOK, test.body), nil
			})
			results, err := index.Search(t.Context(), domain.Query{Header: "fixture"}, nil)
			if (err != nil) != test.fail || len(results) != 0 {
				t.Fatalf("unexpected search result: %d matches, error %v", len(results), err)
			}
			if test.fail {
				assertEngineFailure(t, err, "invalid_response", 0)
			}
			if err != nil && strings.Contains(err.Error(), "private-archive-password") {
				t.Fatal("provider error included the response body")
			}
		})
	}
}

func TestNZBIndexPreservesContextCancellation(t *testing.T) {
	index := NewNZBIndex("nzb-scout/test")
	index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
		return nil, request.Context().Err()
	})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := index.Search(ctx, domain.Query{Header: "private-header"}, nil); !errors.Is(err, context.Canceled) ||
		strings.Contains(err.Error(), "private-header") {
		t.Fatal("expected a safe, detectable cancellation")
	}
}
