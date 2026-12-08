package engines

import (
	"context"
	"errors"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

func TestPublicIndexerSearchAndLazyFetch(t *testing.T) {
	const download = `<nzb><file subject="fixture"><groups><group>alt.binaries.example</group></groups><segments><segment number="1">article@example.invalid</segment></segments></file></nzb>`
	tests := []struct {
		index                           *PublicIndexer
		host, search, term, path, query string
		first, second, subject          string
		groups                          []string
		size                            int64
		monthsAgo, daysAgo              int
	}{
		{
			index: NewBinSearch("nzb-scout/test"), host: "binsearch.info", search: "/search", term: "sample.title_-_part & more",
			path: "/nzb", query: "fixture-1=on", first: "fixture-1", second: "fixture-2", subject: "Sample & chapter",
			groups: []string{"alt.binaries.example"}, size: 1_500_000, monthsAgo: 4,
		},
		{
			index: NewNZBKing("nzb-scout/test"), host: "www.nzbking.com", search: "/", term: "sample title part & more",
			path: "/nzb:abcdef000000000000000001/", first: "abcdef000000000000000001", second: "abcdef000000000000000002", subject: "Sample & chapter (1GB edition)",
			groups: []string{"alt.binaries.example", "alt.binaries.test"}, size: 28_000_000_000, daysAgo: 19,
		},
	}
	for _, test := range tests {
		t.Run(test.index.Name(), func(t *testing.T) {
			fixture, err := os.ReadFile("testdata/" + test.index.Name() + ".html")
			if err != nil {
				t.Fatal(err)
			}
			var requests int
			test.index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
				requests++
				if request.Method != http.MethodGet || request.URL.Scheme != "https" || request.URL.Host != test.host ||
					request.Header.Get("User-Agent") != "nzb-scout/test" || request.Header.Get("Authorization") != "" {
					t.Fatalf("unexpected HTTP request: %v", request)
				}
				switch request.URL.Path {
				case test.search:
					if values := request.URL.Query(); len(values) != 1 || values.Get("q") != test.term || request.Header.Get("Accept") != "text/html" {
						t.Fatalf("unexpected query %v", values)
					}
					return indexFixture(http.StatusOK, string(fixture)), nil
				case test.path:
					if request.URL.RawQuery != test.query || request.Header.Get("Accept") != "application/x-nzb" {
						t.Fatalf("unexpected NZB request: %v", request)
					}
					return indexFixture(http.StatusOK, download), nil
				default:
					t.Fatalf("unexpected request: %v", request.URL)
					return nil, errors.New("unexpected request")
				}
			})
			before := time.Now().UTC().AddDate(0, -test.monthsAgo, -test.daysAgo)
			results, err := test.index.Search(t.Context(), domain.Query{Header: "sample.title_-_part & more", Title: "private", Password: "private"}, nil)
			if err != nil || requests != 1 || len(results) != 2 {
				t.Fatalf("search returned %d results in %d requests: %v", len(results), requests, err)
			}
			after := time.Now().UTC().AddDate(0, -test.monthsAgo, -test.daysAgo)
			first := results[0]
			if first.Ref != test.first || results[1].Ref != test.second || first.Subject != test.subject ||
				first.Poster != "Example poster" || first.Size != test.size || !reflect.DeepEqual(first.Groups, test.groups) ||
				first.PostedAt.Before(before) || first.PostedAt.After(after) || !reflect.DeepEqual(first.Engines, []string{test.index.Name()}) {
				t.Fatalf("unexpected results: %+v", results)
			}
			if _, err := test.index.FetchNZB(t.Context(), domain.Result{Ref: "abc&key=unsafe"}); err == nil || requests != 1 {
				t.Fatal("accepted an invalid download reference")
			}
			body, err := test.index.FetchNZB(t.Context(), first)
			if err != nil || string(body) != download || requests != 2 {
				t.Fatalf("download returned %d bytes in %d requests: %v", len(body), requests, err)
			}
		})
	}
}

func TestBinSearchSendsRepeatedGroupsOnlyInStrictMode(t *testing.T) {
	index := NewBinSearch("test")
	groups := []string{"alt.binaries.example", "alt.binaries.other"}
	query := domain.Query{Header: "test & subject", Groups: groups}
	index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
		values := request.URL.Query()
		if request.URL.Path != "/search" || values.Get("q") != query.Header {
			t.Fatalf("unexpected search request: %s", request.URL)
		}
		if query.LimitGroups {
			if !reflect.DeepEqual(values["group"], groups) || len(values) != 2 {
				t.Fatalf("strict search should send all group parameters, got %v", values)
			}
		} else if len(values) != 1 {
			t.Fatalf("legacy search changed parameters: %v", values)
		}
		return indexFixture(http.StatusOK, `<title>Fixture - Binsearch results</title><form name="r"><i>No results</i> <i>in most popular groups</i></form>`), nil
	})
	for _, strict := range []bool{false, true} {
		query.LimitGroups = strict
		if _, err := index.Search(t.Context(), query, nil); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPublicIndexerRecognizesProviderMiss(t *testing.T) {
	tests := []struct {
		index *PublicIndexer
		body  string
	}{
		{NewBinSearch("test"), `<title>Fixture - Binsearch results</title><form name="r"><i>No results</i> <i>in most popular groups</i></form>`},
		{NewBinSearch("test"), `<title>Binsearch -- Usenet search engine</title><form action="/search"><input name="q" value="fixture"></form>
			<form action="/nzb"><input type="hidden" name="q" value="fixture"><table class="result-table">
			<tbody><tr><th></th><th></th><th>Subject</th><th>Age</th></tr></tbody></table></form>`},
		{NewNZBKing("test"), `<title>NZBKing - Usenet Indexer</title><form class="search"><input name="q"></form>Your search criteria did not match any documents.`},
	}
	for _, test := range tests {
		t.Run(test.index.Name(), func(t *testing.T) {
			test.index.client.Transport = fixtureTransport(func(*http.Request) (*http.Response, error) {
				return indexFixture(http.StatusOK, test.body), nil
			})
			if results, err := test.index.Search(t.Context(), domain.Query{Header: "fixture"}, nil); len(results) != 0 || err != nil {
				t.Fatalf("expected a successful miss, got %v, %v", results, err)
			}
		})
	}
}

func TestPublicIndexerRejectsUnexpectedPageRedirectAndOversizedBody(t *testing.T) {
	index := NewBinSearch("test")
	index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/search":
			return indexFixture(http.StatusOK, `<title>Private challenge</title><p>no results in most popular groups</p><a href="/details/fixture">Result outside table</a>`), nil
		case "/redirect":
			response := indexFixture(http.StatusFound, "")
			response.Header = http.Header{"Location": {"https://example.invalid/elsewhere"}}
			return response, nil
		case "/large":
			return indexFixture(http.StatusOK, "oversized"), nil
		case "/stream":
			response := indexFixture(http.StatusOK, "oversized")
			response.ContentLength = -1
			return response, nil
		default:
			t.Fatalf("unexpected request: %v", request.URL)
			return nil, errors.New("unexpected request")
		}
	})
	_, err := index.Search(t.Context(), domain.Query{Header: "fixture"}, nil)
	assertEngineFailure(t, err, "unrecognized_page", 0)
	if strings.Contains(err.Error(), "Private challenge") {
		t.Fatalf("expected a safe unrecognized-page error, got %v", err)
	}
	_, err = index.get(t.Context(), "/redirect", "text/html", 4)
	assertEngineFailure(t, err, "redirect", http.StatusFound)
	for _, path := range []string{"/large", "/stream"} {
		_, err := index.get(t.Context(), path, "text/html", 4)
		assertEngineFailure(t, err, "response_too_large", 0)
	}
}

func TestBinSearchRejectsUnparseableCandidateRows(t *testing.T) {
	index := NewBinSearch("test")
	index.client.Transport = fixtureTransport(func(*http.Request) (*http.Response, error) {
		return indexFixture(http.StatusOK, `<title>Binsearch -- Usenet search engine</title><form action="/search"><input name="q"></form>
			<form action="/nzb"><table class="result-table"><tbody><tr><th>Subject</th><th>Age</th></tr>
			<tr><td>Unrecognized candidate</td><td>1 d</td></tr></tbody></table></form>`), nil
	})
	_, err := index.Search(t.Context(), domain.Query{Header: "fixture"}, nil)
	assertEngineFailure(t, err, "unrecognized_page", 0)
}

func TestPublicIndexerPreservesContextCancellation(t *testing.T) {
	index := NewNZBKing("test")
	index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
		return nil, request.Context().Err()
	})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := index.Search(ctx, domain.Query{Header: "private header"}, nil); !errors.Is(err, context.Canceled) ||
		strings.Contains(err.Error(), "private") {
		t.Fatalf("expected a safe cancellation error, got %v", err)
	}
}
