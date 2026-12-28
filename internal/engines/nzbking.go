package engines

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"

	"github.com/PuerkitoBio/goquery"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

var errNZBKingSignedOut = errors.New("NZBKing session is signed out")

// nzbKingCookieJar serializes cookie access and lets an expired session be discarded.
type nzbKingCookieJar struct {
	mu  sync.Mutex
	jar http.CookieJar
}

func newNZBKingCookieJar() *nzbKingCookieJar {
	jar, _ := cookiejar.New(nil)
	return &nzbKingCookieJar{jar: jar}
}

func (jar *nzbKingCookieJar) SetCookies(origin *url.URL, cookies []*http.Cookie) {
	jar.mu.Lock()
	defer jar.mu.Unlock()
	jar.jar.SetCookies(origin, cookies)
}

func (jar *nzbKingCookieJar) Cookies(origin *url.URL) []*http.Cookie {
	jar.mu.Lock()
	defer jar.mu.Unlock()
	return jar.jar.Cookies(origin)
}

func (jar *nzbKingCookieJar) clear() {
	jar.mu.Lock()
	defer jar.mu.Unlock()
	jar.jar, _ = cookiejar.New(nil)
}

// ensureNZBKingSignedIn is a no-op for the other public indexers.
func (index *PublicIndexer) ensureNZBKingSignedIn(ctx context.Context) error {
	if index.name != "nzbking" {
		return nil
	}
	if index.username == "" || index.password == "" {
		return errors.New("NZBKing requires account credentials")
	}
	index.authMu.Lock()
	defer index.authMu.Unlock()
	if index.authenticated {
		return nil
	}
	return index.signInNZBKing(ctx)
}

// signInNZBKing follows NZBKing's CSRF form contract. The caller holds authMu.
func (index *PublicIndexer) signInNZBKing(ctx context.Context) error {
	body, err := index.getOnce(ctx, "/signin.html", "text/html", maxSearchSize)
	if err != nil {
		return err
	}
	document, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return &domain.EngineFailure{Code: "unrecognized_page"}
	}
	token, ok := document.Find(`form[action="/signin/"] input[name="csrfmiddlewaretoken"]`).First().Attr("value")
	if !ok || token == "" {
		return &domain.EngineFailure{Code: "unrecognized_page"}
	}

	form := url.Values{
		"csrfmiddlewaretoken": {token},
		"currenturl":          {""},
		"user":                {index.username},
		"current-password":    {index.password},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, index.origin+"/signin/", strings.NewReader(form.Encode()))
	if err != nil {
		return engineHTTPFailure(ctx, err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Origin", index.origin)
	request.Header.Set("Referer", index.origin+"/signin.html")
	request.Header.Set("User-Agent", index.userAgent)
	body, err = readEngineHTTP(index.client, request, maxSearchSize)
	if err != nil {
		var failure *domain.EngineFailure
		if errors.As(err, &failure) && (failure.HTTPStatus == http.StatusTooManyRequests || failure.HTTPStatus == http.StatusServiceUnavailable) {
			return &domain.EngineFailure{Code: "authentication_unavailable", HTTPStatus: failure.HTTPStatus}
		}
		return err
	}
	var outcome struct {
		Status int `json:"status"`
	}
	if err := json.Unmarshal(body, &outcome); err != nil {
		return &domain.EngineFailure{Code: "invalid_response"}
	}
	switch outcome.Status {
	case 0, 1:
		index.authenticated = true
		return nil
	case 3:
		return &domain.EngineFailure{Code: "authentication_unavailable"}
	default:
		return &domain.EngineFailure{Code: "authentication_failed"}
	}
}

func (index *PublicIndexer) discardNZBKingSession() {
	if index.name != "nzbking" {
		return
	}
	index.authMu.Lock()
	defer index.authMu.Unlock()
	index.authenticated = false
	if jar, ok := index.client.Jar.(*nzbKingCookieJar); ok {
		jar.clear()
	}
}

func nzbKingSignedOutDocument(document *goquery.Document) bool {
	return document.Find(`a[href="/signin.html"], .paywall, .paywall-muted`).Length() > 0
}

func nzbKingSignedOutBody(body []byte) bool {
	const inspectionLimit = 64 * 1024
	if len(body) > inspectionLimit {
		body = body[:inspectionLimit]
	}
	text := strings.ToLower(string(body))
	return strings.Contains(text, `href="/signin.html"`) || strings.Contains(text, `href='/signin.html'`) ||
		strings.Contains(text, "paywall-muted")
}
