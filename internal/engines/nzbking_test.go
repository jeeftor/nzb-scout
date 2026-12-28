package engines

import (
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

const (
	fixtureNZBKingUser     = "fixture-king-user"
	fixtureNZBKingPassword = "fixture-king-password"
	fixtureNZBKingCSRF     = "fixture-csrf-token"
)

func nzbKingAuthFixture(t *testing.T, request *http.Request) *http.Response {
	t.Helper()
	switch request.URL.Path {
	case "/signin.html":
		if request.Method != http.MethodGet || request.Header.Get("Accept") != "text/html" {
			t.Fatalf("unexpected sign-in page request: %s %s accept=%q", request.Method, request.URL, request.Header.Get("Accept"))
		}
		response := indexFixture(http.StatusOK, `<form action="/signin/" method="post"><input type="hidden" name="csrfmiddlewaretoken" value="`+fixtureNZBKingCSRF+`"></form>`)
		response.Header = http.Header{"Set-Cookie": {"__Host-nzbking-csrf=fixture-csrf-cookie; Path=/; Secure"}}
		return response
	case "/signin/":
		if request.Method != http.MethodPost || request.Header.Get("Accept") != "application/json" ||
			request.Header.Get("Content-Type") != "application/x-www-form-urlencoded" ||
			request.Header.Get("Origin") != "https://www.nzbking.com" ||
			request.Header.Get("Referer") != "https://www.nzbking.com/signin.html" {
			t.Fatalf("unexpected sign-in submission: %s %s headers=%v", request.Method, request.URL, request.Header)
		}
		if err := request.ParseForm(); err != nil {
			t.Fatalf("could not parse sign-in form: %v", err)
		}
		values := request.PostForm
		if values.Get("csrfmiddlewaretoken") != fixtureNZBKingCSRF || values.Get("user") != fixtureNZBKingUser ||
			values.Get("current-password") != fixtureNZBKingPassword || !values.Has("currenturl") || values.Get("currenturl") != "" || len(values) != 4 {
			t.Fatalf("unexpected sign-in form fields: %v", values)
		}
		response := indexFixture(http.StatusOK, `{"ok":true,"status":0,"reason":"ok"}`)
		response.Header = http.Header{"Set-Cookie": {"nzbking-session=fixture-session; Path=/; Secure; HttpOnly"}}
		return response
	}
	return nil
}

func requireNZBKingSession(t *testing.T, request *http.Request) {
	t.Helper()
	if cookie := request.Header.Get("Cookie"); !strings.Contains(cookie, "nzbking-session=fixture-session") {
		t.Fatalf("%s did not carry the signed-in session cookie: %q", request.URL.Path, cookie)
	}
}

func TestNZBKingReauthenticatesExpiredSearchSessionOnce(t *testing.T) {
	index := NewNZBKing("nzb-scout/test", fixtureNZBKingUser, fixtureNZBKingPassword)
	fixture, err := os.ReadFile("testdata/nzbking.html")
	if err != nil {
		t.Fatal(err)
	}
	var signins, searches int
	index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
		if response := nzbKingAuthFixture(t, request); response != nil {
			if request.URL.Path == "/signin/" {
				signins++
			}
			return response, nil
		}
		requireNZBKingSession(t, request)
		if request.URL.Path != "/" || request.URL.Query().Get("q") != "fixture" {
			t.Fatalf("unexpected search request: %s", request.URL)
		}
		searches++
		if searches == 1 {
			return indexFixture(http.StatusOK, `<title>NZBKing - Usenet Indexer</title><a href="/signin.html">Sign in</a><div class="paywall-muted">Sign in required</div>`), nil
		}
		return indexFixture(http.StatusOK, string(fixture)), nil
	})

	results, err := index.Search(t.Context(), domain.Query{Header: "fixture"}, nil)
	if err != nil || len(results) != 2 || signins != 2 || searches != 2 {
		t.Fatalf("reauthenticated search got %d results, %d sign-ins, %d searches: %v", len(results), signins, searches, err)
	}
}

func TestNZBKingReauthenticatesExpiredFetchSessionOnce(t *testing.T) {
	index := NewNZBKing("nzb-scout/test", fixtureNZBKingUser, fixtureNZBKingPassword)
	const download = `<nzb><file subject="fixture"/></nzb>`
	var signins, fetches int
	index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
		if response := nzbKingAuthFixture(t, request); response != nil {
			if request.URL.Path == "/signin/" {
				signins++
			}
			return response, nil
		}
		requireNZBKingSession(t, request)
		if request.URL.Path != "/nzb:abcdef000000000000000001/" || request.Header.Get("Accept") != "application/x-nzb" {
			t.Fatalf("unexpected fetch request: %s accept=%q", request.URL, request.Header.Get("Accept"))
		}
		fetches++
		if fetches == 1 {
			return indexFixture(http.StatusOK, `<html><a href="/signin.html">Sign in</a><div class="paywall-muted">Sign in required</div></html>`), nil
		}
		return indexFixture(http.StatusOK, download), nil
	})

	body, err := index.FetchNZB(t.Context(), domain.Result{Ref: "abcdef000000000000000001"})
	if err != nil || string(body) != download || signins != 2 || fetches != 2 {
		t.Fatalf("reauthenticated fetch got %d bytes, %d sign-ins, %d fetches: %v", len(body), signins, fetches, err)
	}
}

func TestNZBKingClassifiesSignInFailuresSafely(t *testing.T) {
	tests := []struct {
		name     string
		response string
		code     string
	}{
		{"rejected credentials", `{"ok":false,"status":2,"reason":"bad_credentials"}`, "authentication_failed"},
		{"unavailable", `{"ok":false,"status":3,"reason":"unavailable"}`, "authentication_unavailable"},
		{"malformed response", `<html>not json</html>`, "invalid_response"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			index := NewNZBKing("nzb-scout/test", fixtureNZBKingUser, fixtureNZBKingPassword)
			var searches int
			index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
				switch request.URL.Path {
				case "/signin.html":
					return indexFixture(http.StatusOK, `<form action="/signin/"><input name="csrfmiddlewaretoken" value="`+fixtureNZBKingCSRF+`"></form>`), nil
				case "/signin/":
					if err := request.ParseForm(); err != nil || request.PostForm.Get("user") != fixtureNZBKingUser || request.PostForm.Get("current-password") != fixtureNZBKingPassword {
						t.Fatalf("sign-in did not submit the configured credentials correctly: %v", err)
					}
					return indexFixture(http.StatusOK, test.response), nil
				case "/":
					searches++
					return indexFixture(http.StatusOK, ""), nil
				default:
					t.Fatalf("unexpected request: %s", request.URL)
					return nil, errors.New("unexpected request")
				}
			})
			_, err := index.Search(t.Context(), domain.Query{Header: "fixture"}, nil)
			assertEngineFailure(t, err, test.code, 0)
			if searches != 0 {
				t.Fatal("a failed sign-in still reached search")
			}
			for _, secret := range []string{fixtureNZBKingUser, fixtureNZBKingPassword, "bad_credentials", "not json"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("sign-in error exposed %q: %v", secret, err)
				}
			}
		})
	}
}

func TestNZBKingRejectsMissingCredentialsAndSignInContractChanges(t *testing.T) {
	index := NewNZBKing("nzb-scout/test", fixtureNZBKingUser, "")
	if _, err := index.Search(t.Context(), domain.Query{Header: "fixture"}, nil); err == nil || !strings.Contains(err.Error(), "requires account credentials") {
		t.Fatalf("missing password did not fail validation: %v", err)
	}

	index = NewNZBKing("nzb-scout/test", fixtureNZBKingUser, fixtureNZBKingPassword)
	index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path != "/signin.html" {
			t.Fatalf("sign-in contract test reached %s", request.URL)
		}
		return indexFixture(http.StatusOK, `<form action="/signin/"><input name="other" value="fixture"></form>`), nil
	})
	_, err := index.Search(t.Context(), domain.Query{Header: "fixture"}, nil)
	assertEngineFailure(t, err, "unrecognized_page", 0)
}

func TestNZBKingRetriesASignedOutRequestOnlyOnce(t *testing.T) {
	index := NewNZBKing("nzb-scout/test", fixtureNZBKingUser, fixtureNZBKingPassword)
	var signins, searches int
	index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
		if response := nzbKingAuthFixture(t, request); response != nil {
			if request.URL.Path == "/signin/" {
				signins++
			}
			return response, nil
		}
		requireNZBKingSession(t, request)
		searches++
		return indexFixture(http.StatusOK, `<title>NZBKing - Usenet Indexer</title><a href="/signin.html">Sign in</a><div class="paywall-muted">Sign in required</div>`), nil
	})
	_, err := index.Search(t.Context(), domain.Query{Header: "fixture"}, nil)
	assertEngineFailure(t, err, "authentication_failed", 0)
	if signins != 2 || searches != 2 {
		t.Fatalf("signed-out search retried with %d sign-ins and %d searches", signins, searches)
	}
	for _, secret := range []string{fixtureNZBKingUser, fixtureNZBKingPassword, fixtureNZBKingCSRF} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("retry failure exposed %q: %v", secret, err)
		}
	}
}

func TestNZBKingClassifiesSignInRateLimitAndRejectsRedirects(t *testing.T) {
	for _, test := range []struct {
		name       string
		status     int
		code       string
		httpStatus int
	}{
		{"rate limited", http.StatusTooManyRequests, "authentication_unavailable", http.StatusTooManyRequests},
		{"service unavailable", http.StatusServiceUnavailable, "authentication_unavailable", http.StatusServiceUnavailable},
		{"redirect", http.StatusFound, "redirect", http.StatusFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			index := NewNZBKing("nzb-scout/test", fixtureNZBKingUser, fixtureNZBKingPassword)
			index.client.Transport = fixtureTransport(func(request *http.Request) (*http.Response, error) {
				switch request.URL.Path {
				case "/signin.html":
					return indexFixture(http.StatusOK, `<form action="/signin/"><input name="csrfmiddlewaretoken" value="`+fixtureNZBKingCSRF+`"></form>`), nil
				case "/signin/":
					response := indexFixture(test.status, "")
					if test.status == http.StatusFound {
						response.Header = http.Header{"Location": {"https://example.invalid/signin"}}
					}
					return response, nil
				default:
					t.Fatalf("unexpected request: %s", request.URL)
					return nil, errors.New("unexpected request")
				}
			})
			_, err := index.Search(t.Context(), domain.Query{Header: "fixture"}, nil)
			assertEngineFailure(t, err, test.code, test.httpStatus)
		})
	}
}
