package engines

import (
	"context"
	"errors"
	"fmt"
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
			index: NewNZBKing("nzb-scout/test", fixtureNZBKingUser, fixtureNZBKingPassword), host: "www.nzbking.com", search: "/", term: "sample title part & more",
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
				if request.URL.Scheme != "https" || request.URL.Host != test.host ||
					request.Header.Get("User-Agent") != "nzb-scout/test" || request.Header.Get("Authorization") != "" {
					t.Fatalf("unexpected HTTP request: %v", request)
				}
				if test.index.Name() == "nzbking" {
					if response := nzbKingAuthFixture(t, request); response != nil {
						return response, nil
					}
					requireNZBKingSession(t, request)
				}
				if request.Method != http.MethodGet {
					t.Fatalf("unexpected HTTP method: %v", request)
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
			wantRequests := 1
			if test.index.Name() == "nzbking" {
				wantRequests += 2
			}
			if err != nil || requests != wantRequests || len(results) != 2 {
				t.Fatalf("search returned %d results in %d requests: %v", len(results), requests, err)
			}
			after := time.Now().UTC().AddDate(0, -test.monthsAgo, -test.daysAgo)
			first := results[0]
			if first.Ref != test.first || results[1].Ref != test.second || first.Subject != test.subject ||
				first.Poster != "Example poster" || first.Size != test.size || !reflect.DeepEqual(first.Groups, test.groups) ||
				first.PostedAt.Before(before) || first.PostedAt.After(after) || !reflect.DeepEqual(first.Engines, []string{test.index.Name()}) {
				t.Fatalf("unexpected results: %+v", results)
			}
			if _, err := test.index.FetchNZB(t.Context(), domain.Result{Ref: "abc&key=unsafe"}); err == nil || requests != wantRequests {
				t.Fatal("accepted an invalid download reference")
			}
			body, err := test.index.FetchNZB(t.Context(), first)
			if err != nil || string(body) != download || requests != wantRequests+1 {
				t.Fatalf("download returned %d bytes in %d requests: %v", len(body), requests, err)
			}
		})
	}
}

func binSearchPageFixture(id, subject string, next bool) string {
	class, disabled := "next disabled", "true"
	if next {
		class, disabled = "next", "false"
	}
	return fmt.Sprintf(`<title>Binsearch -- Usenet search engine</title>
		<ul role="navigation" aria-label="Pagination"><li class="%s"><a aria-disabled="%s" aria-label="Next page">&gt;</a></li></ul>
		<form action="/nzb"><table class="result-table"><tbody>
		<tr><th></th><th></th><th>Subject</th><th>Age</th></tr>
		<tr><td>1.</td><td><input type="checkbox" name="%s"></td><td><a href="/details/%s">%s</a></td><td>1 month</td></tr>
		</tbody></table></form>`, class, disabled, id, id, subject)
}

func TestBinSearchFollowsPaginationWithGroups(t *testing.T) {
	index := NewBinSearch("nzb-scout/test")
	groups := []string{"alt.binaries.example", "alt.binaries.other"}
	var requests int
	index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
		requests++
		values := request.URL.Query()
		if request.URL.Path != "/search" || values.Get("q") != "fixture" || !reflect.DeepEqual(values["group"], groups) {
			t.Fatalf("unexpected search request: %s", request.URL)
		}
		page, numbered := values["page"]
		switch {
		case !numbered:
			if len(values) != 2 {
				t.Fatalf("first page changed parameters: %v", values)
			}
			return indexFixture(http.StatusOK, binSearchPageFixture("first-page", "First result", true)), nil
		case len(page) == 1 && page[0] == "1":
			if len(values) != 3 {
				t.Fatalf("later page did not preserve parameters: %v", values)
			}
			return indexFixture(http.StatusOK, binSearchPageFixture("second-page", "Second result", false)), nil
		default:
			t.Fatalf("unexpected page parameters %v", page)
			return nil, errors.New("unexpected page")
		}
	})

	results, err := index.Search(t.Context(), domain.Query{Header: "fixture", Groups: groups, LimitGroups: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if requests != 2 || len(results) != 2 || results[0].Ref != "first-page" || results[1].Ref != "second-page" ||
		results[0].Subject != "First result" || results[1].Subject != "Second result" {
		t.Fatalf("pagination returned %d results in %d requests: %+v", len(results), requests, results)
	}
}

func TestBinSearchProbesExactMaxResultsThenStops(t *testing.T) {
	index := NewBinSearch("nzb-scout/test")
	var requests int
	index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
		requests++
		if !request.URL.Query().Has("page") {
			return indexFixture(http.StatusOK, binSearchPageFixture("first-page", "First result", true)), nil
		}
		return indexFixture(http.StatusOK, binSearchPageFixture("second-page", "Second result", true)), nil
	})

	results, err := index.Search(t.Context(), domain.Query{Header: "fixture", MaxResults: 1}, nil)
	if err != nil || requests != 2 || len(results) != 2 || results[0].Ref != "first-page" || results[1].Ref != "second-page" {
		t.Fatalf("limited pagination returned %d results in %d requests: %v", len(results), requests, err)
	}
}

func TestResultLimitExceededCountsStrictGroupMatches(t *testing.T) {
	query := domain.Query{MaxResults: 1, LimitGroups: true, Groups: []string{"alt.binaries.example"}}
	results := []domain.Result{{Groups: []string{"alt.binaries.other"}}}
	if resultLimitExceeded(query, results) {
		t.Fatal("an unmatched strict-group row counted toward the result limit")
	}
	results = append(results, domain.Result{Groups: []string{"alt.binaries.example"}}, domain.Result{Groups: []string{"alt.binaries.example", "alt.binaries.other"}})
	if !resultLimitExceeded(query, results) {
		t.Fatal("matching strict-group rows did not exceed the result limit")
	}
	if resultLimitExceeded(domain.Query{MaxResults: 3}, results) {
		t.Fatal("an exact unfiltered result count was treated as truncation")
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
		{NewNZBKing("test", fixtureNZBKingUser, fixtureNZBKingPassword), `<title>NZBKing - Usenet Indexer</title><form class="search"><input name="q"></form>Your search criteria did not match any documents.`},
	}
	for _, test := range tests {
		t.Run(test.index.Name(), func(t *testing.T) {
			test.index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
				if test.index.Name() == "nzbking" {
					if response := nzbKingAuthFixture(t, request); response != nil {
						return response, nil
					}
					requireNZBKingSession(t, request)
				}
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
	index := NewNZBKing("test", fixtureNZBKingUser, fixtureNZBKingPassword)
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
