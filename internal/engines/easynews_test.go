package engines

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nzb"
)

func TestEasynewsSearchAndFetch(t *testing.T) {
	const (
		username = "easy-fixture-user"
		password = "easy-fixture-password"
		header   = "header + & / ?"
	)
	easy := NewEasynews("nzb-scout/test", username, password)
	const searchFixture = `{"data": [
	  {"0": "ignore-unset", "10": "unrelated"},
	  {"0": "article-a", "7": "fixture poster", "10": "book", "11": "m4b", "19": "set-first", "sig": "sig-a+/=", "ts": 1720733190},
	  {"0": "ignore-other", "19": "set-second", "sig": "ignore"},
	  {"0": "article-b", "10": "repair", "11": "par2", "19": "set-first", "sig": "sig-b"}
	]}`
	const downloadFixture = `<nzb><file subject="book.m4b"><groups><group>example.group</group></groups><segments><segment number="1">article@example.invalid</segment></segments></file></nzb>`
	easy.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
		user, pass, ok := request.BasicAuth()
		if !ok || user != username || pass != password || request.Header.Get("User-Agent") != "nzb-scout/test" {
			t.Fatal("request did not send the configured Basic authorization and user agent")
		}
		if request.URL.Scheme != "https" || request.URL.Host != "members.easynews.com" || request.URL.User != nil {
			t.Fatal("request changed the Easynews origin or used URL credentials")
		}
		switch request.URL.Path {
		case "/2.0/search/solr-search/":
			want := url.Values{
				"fly": {"2"}, "pby": {"1000"}, "pno": {"1"}, "sS": {"0"}, "st": {"adv"}, "safeO": {"0"}, "sb": {"1"},
				"s1": {"dtime"}, "s1d": {"-"}, "s2": {"nsubject"}, "s2d": {"+"}, "s3": {"nrfile"}, "s3d": {"+"}, "gps": {header},
			}
			if request.Method != http.MethodGet || !reflect.DeepEqual(request.URL.Query(), want) {
				t.Fatal("search used an unexpected method or query")
			}
			return indexFixture(http.StatusOK, searchFixture), nil
		case "/2.0/api/dl-nzb":
			if request.Method != http.MethodPost || request.URL.RawQuery != "" {
				t.Fatal("download used an unexpected method or query")
			}
			kind, params, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
			if err != nil || kind != "multipart/form-data" {
				t.Fatal("download did not use multipart form data")
			}
			multipartFields := make(map[string]string)
			reader := multipart.NewReader(request.Body, params["boundary"])
			for {
				part, err := reader.NextPart()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				value, err := io.ReadAll(part)
				if err != nil {
					t.Fatal(err)
				}
				multipartFields[part.FormName()] = string(value)
			}
			want := map[string]string{
				"autoNZB":        "1",
				"0&sig=sig-a+/=": "article-a|Ym9vaw:bTRi",
				"1&sig=sig-b":    "article-b|cmVwYWly:cGFyMg",
			}
			if !reflect.DeepEqual(multipartFields, want) {
				t.Fatalf("download fields differ: %v", multipartFields)
			}
			return indexFixture(http.StatusOK, downloadFixture), nil
		}
		t.Fatal("unexpected request path")
		return nil, errors.New("unexpected request")
	})

	results, err := easy.Search(t.Context(), domain.Query{Header: header, Password: "archive-private", Title: "title-private"}, nil)
	if err != nil || len(results) != 1 {
		t.Fatalf("expected one Easynews set, got %d results and %v", len(results), err)
	}
	result := results[0]
	if !reflect.DeepEqual(result.Engines, []string{"easynews"}) || result.Subject != "book.m4b" ||
		result.Poster != "fixture poster" || result.Files != 2 || !result.PostedAt.Equal(time.Unix(1720733190, 0)) {
		t.Fatal("the first Easynews set did not produce the expected result")
	}
	for _, value := range []string{username, password, "archive-private", "title-private", "set-first", "set-second", "ignore"} {
		if strings.Contains(result.Ref, value) {
			t.Fatal("download reference contains unrelated or private fields")
		}
	}
	data, err := easy.FetchNZB(t.Context(), result)
	if err != nil || string(data) != downloadFixture {
		t.Fatalf("could not download the Easynews NZB: %v", err)
	}
	if _, err := nzb.Normalize(data, "book", ""); err != nil {
		t.Fatalf("Easynews NZB could not be normalized: %v", err)
	}
}

func TestEasynewsIgnoresUnusableTimestamps(t *testing.T) {
	for _, field := range []string{"", `,"ts":null`, `,"ts":"invalid"`, `,"ts":0`, `,"ts":-1`, `,"ts":1720733190000`} {
		easy := NewEasynews("nzb-scout/test", "synthetic-user", "synthetic-password")
		easy.client.Transport = fixtureTransport(func(*http.Request) (*http.Response, error) {
			return indexFixture(http.StatusOK, `{"data":[{"0":"row","19":"set","sig":"fixture"`+field+`}]}`), nil
		})
		results, err := easy.Search(t.Context(), domain.Query{Header: "fixture"}, nil)
		if err != nil || len(results) != 1 || !results[0].PostedAt.IsZero() {
			t.Fatalf("timestamp field %q returned %+v, %v", field, results, err)
		}
	}
}

func TestEasynewsDistinguishesMissAndInvalidResponse(t *testing.T) {
	tests := []struct {
		name string
		body string
		fail bool
	}{
		{"empty page", `{"data":[]}`, false},
		{"empty result", `{"data":null}`, false},
		{"rows without sets", `{"data":[{"0":"row"}]}`, false},
		{"missing data", `{"error":"do-not-echo"}`, true},
		{"malformed search", `<html>do-not-echo</html>`, true},
		{"invalid first set", `{"data":[{"0":"row","19":"set","sig":"do-not-echo\r\nfoo"}]}`, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			easy := NewEasynews("nzb-scout/test", "synthetic-user", "synthetic-password")
			easy.client.Transport = fixtureTransport(func(*http.Request) (*http.Response, error) {
				return indexFixture(http.StatusOK, test.body), nil
			})
			results, err := easy.Search(t.Context(), domain.Query{Header: "fixture"}, nil)
			if len(results) != 0 || (err != nil) != test.fail {
				t.Fatalf("unexpected Easynews search status: %d results, %v", len(results), err)
			}
			if test.fail {
				assertEngineFailure(t, err, "invalid_response", 0)
			}
			if err != nil && strings.Contains(err.Error(), "do-not-echo") {
				t.Fatal("provider error included the response body")
			}
		})
	}
}

func TestEasynewsRejectsRedirectAndOversizedResponse(t *testing.T) {
	easy := NewEasynews("nzb-scout/test", "synthetic-user", "synthetic-password")
	calls := 0
	easy.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
		calls++
		switch request.URL.Path {
		case "/redirect":
			response := indexFixture(http.StatusTemporaryRedirect, "")
			response.Header = http.Header{"Location": {"http://members.easynews.com/downgrade"}}
			return response, nil
		case "/large":
			return indexFixture(http.StatusOK, "01234"), nil
		case "/stream":
			response := indexFixture(http.StatusOK, "01234")
			response.ContentLength = -1
			return response, nil
		default:
			t.Fatal("followed Easynews redirect")
			return nil, errors.New("unexpected request")
		}
	})
	_, err := easy.request(t.Context(), http.MethodGet, "/redirect", "", "application/json", nil, 4)
	assertEngineFailure(t, err, "redirect", http.StatusTemporaryRedirect)
	for _, path := range []string{"/large", "/stream"} {
		_, err := easy.request(t.Context(), http.MethodGet, path, "", "application/json", nil, 4)
		assertEngineFailure(t, err, "response_too_large", 0)
	}
	if calls != 3 {
		t.Fatal("a redirect made an extra request")
	}
}

func TestEasynewsRejectsInvalidReferenceBeforeRequest(t *testing.T) {
	easy := NewEasynews("nzb-scout/test", "synthetic-user", "synthetic-password")
	easy.client.Transport = fixtureTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("made a request without a usable reference")
		return nil, errors.New("unexpected request")
	})
	for _, ref := range []string{"", `[]`, `[{"0":"id","sig":"header\nnext"}]`} {
		if _, err := easy.FetchNZB(t.Context(), domain.Result{Ref: ref}); err == nil {
			t.Fatal("invalid download reference was accepted")
		}
	}
}

func TestEasynewsKeepsCredentialsAndQueryOutOfTransportErrors(t *testing.T) {
	easy := NewEasynews("nzb-scout/test", "synthetic-user", "synthetic-password")
	easy.client.Transport = fixtureTransport(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("synthetic-user synthetic-password secret-query")
	})
	_, err := easy.Search(t.Context(), domain.Query{Header: "secret-query"}, nil)
	assertEngineFailure(t, err, "transport_error", 0)
	for _, secret := range []string{"synthetic-user", "synthetic-password", "secret-query"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatal("transport error included request data")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = easy.Search(ctx, domain.Query{Header: "secret-query"}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatal("search lost its context cancellation")
	}
}
