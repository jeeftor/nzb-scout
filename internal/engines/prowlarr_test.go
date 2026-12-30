package engines

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

const prowlarrFixtureKey = "fixture-prowlarr-key"

func prowlarrFixture(t *testing.T, handle http.HandlerFunc) *Prowlarr {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != prowlarrFixtureKey || r.URL.Query().Has("apikey") {
			t.Error("the API key must travel only in its header")
		}
		handle(w, r)
	}))
	t.Cleanup(server.Close)
	client, err := NewProwlarr(server.URL+"/prowlarr", prowlarrFixtureKey, "nzb-scout/test")
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestProwlarrListsEnabledUsenetIndexersWithSafeNames(t *testing.T) {
	client := prowlarrFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/prowlarr/api/v1/indexer" {
			t.Errorf("path = %s", r.URL.Path)
		}
		io.WriteString(w, `[{"id":1,"name":"NZB.su","enable":true,"protocol":"usenet"},
			{"id":2,"name":"A, B & C","enable":true,"protocol":"usenet"},
			{"id":3,"name":"nzb.su","enable":true,"protocol":"usenet"},
			{"id":4,"name":"Off","enable":false,"protocol":"usenet"},
			{"id":5,"name":"Torrent","enable":true,"protocol":"torrent"}]`)
	})
	indexers, err := client.Indexers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, engine := range client.Engines(indexers) {
		names = append(names, engine.Name())
	}
	want := []string{"prowlarr-NZB.su", "prowlarr-A--B---C", "prowlarr-nzb.su-3"}
	if !slices.Equal(names, want) {
		t.Fatalf("names = %q, want %q", names, want)
	}
}

func TestProwlarrSearchKeepsNoCredentialInResults(t *testing.T) {
	client := prowlarrFixture(t, func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if r.URL.Path != "/prowlarr/7/api" || query.Get("t") != "search" || query.Get("q") != "a header" || query.Get("limit") != "100" {
			t.Errorf("request = %s", r.URL)
		}
		io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="1.0" xmlns:newznab="http://www.newznab.com/DTD/2010/feeds/attributes/"><channel>
<item><title>A post</title><pubDate>Tue, 01 Dec 2026 12:00:00 +0000</pubDate><size>1234</size>
<enclosure url="http://prowlarr:9696/7/download?apikey=fixture-prowlarr-key&amp;link=abc&amp;file=A+post" type="application/x-nzb"/>
<newznab:attr name="files" value="3"/></item>
<item><title>No link</title></item></channel></rss>`)
	})
	engine := client.Engines([]ProwlarrIndexer{{ID: 7, Name: "Seven"}})[0]
	results, err := engine.Search(t.Context(), domain.Query{Header: " a header "}, nil)
	if err != nil || len(results) != 1 {
		t.Fatalf("results = %#v, %v", results, err)
	}
	result := results[0]
	posted := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if result.Subject != "A post" || result.Size != 1234 || result.Files != 3 || !result.PostedAt.Equal(posted) {
		t.Errorf("result = %#v", result)
	}
	if result.Ref != "file=A+post&link=abc" || strings.Contains(result.Ref, prowlarrFixtureKey) {
		t.Errorf("ref = %q", result.Ref)
	}
}

func TestProwlarrReportsIndexerFailures(t *testing.T) {
	for name, test := range map[string]struct {
		status int
		body   string
		code   string
	}{
		"rate limited": {http.StatusTooManyRequests, `<error code="429" description="limit"/>`, "http_status"},
		"error body":   {http.StatusOK, `<error code="100" description="bad key"/>`, "invalid_response"},
		"not XML":      {http.StatusOK, `<html>`, "invalid_response"},
	} {
		t.Run(name, func(t *testing.T) {
			client := prowlarrFixture(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(test.status)
				io.WriteString(w, test.body)
			})
			_, err := client.Engines([]ProwlarrIndexer{{ID: 1, Name: "one"}})[0].Search(t.Context(), domain.Query{Header: "x"}, nil)
			var failure *domain.EngineFailure
			if !errors.As(err, &failure) || failure.Code != test.code {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestProwlarrDownloadFollowsIndexerRedirectWithoutTheKey(t *testing.T) {
	indexer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "" || r.Header.Get("Referer") != "" {
			t.Error("the indexer received Prowlarr's details")
		}
		io.WriteString(w, `<nzb/>`)
	}))
	defer indexer.Close()
	client := prowlarrFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/prowlarr/1/download" || r.URL.Query().Get("link") != "abc" {
			t.Errorf("request = %s", r.URL)
		}
		http.Redirect(w, r, indexer.URL+"/getnzb", http.StatusMovedPermanently)
	})
	engine := client.Engines([]ProwlarrIndexer{{ID: 1, Name: "one"}})[0]
	body, err := engine.FetchNZB(t.Context(), domain.Result{Ref: "file=a&link=abc"})
	if err != nil || string(body) != "<nzb/>" {
		t.Fatalf("body = %q, %v", body, err)
	}
}
