package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jeeftor/nzb-scout/internal/abook"
	"github.com/jeeftor/nzb-scout/internal/domain"
)

func mountAbook(mux *http.ServeMux, client *abook.Client, baseURL string) {
	mux.HandleFunc("GET /api/v1/abook/status", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"configured": client != nil})
	})
	mux.HandleFunc("GET /api/v1/abook/capabilities", abookRead(client, baseURL, func(ctx context.Context, _ *http.Request) (any, error) {
		return client.Key(ctx)
	}))
	mux.HandleFunc("GET /api/v1/abook/books", abookRead(client, baseURL, func(ctx context.Context, r *http.Request) (any, error) {
		query, err := abookQuery(r.URL.RawQuery)
		if err != nil {
			return nil, err
		}
		return client.Books(ctx, query)
	}))
}

func abookQuery(raw string) (url.Values, error) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return nil, invalidQuery("Enter valid catalogue search filters.")
	}
	return abookFilters(values)
}

// abookFilters validates catalogue filters from any source, including MCP tool arguments.
func abookFilters(values url.Values) (url.Values, error) {
	query := make(url.Values)
	for name, items := range values {
		switch name {
		case "title", "author", "narrator", "series", "board", "before":
		default:
			return nil, invalidQuery("Unknown catalogue search filter.")
		}
		if len(items) != 1 {
			return nil, invalidQuery("Use each catalogue filter only once.")
		}
		value := strings.TrimSpace(items[0])
		maxChars := 120
		if name == "before" {
			value = items[0]
			maxChars = 512
		}
		if !validInput(value, 4*maxChars) || utf8.RuneCountInString(value) > maxChars {
			return nil, invalidQuery("One of the catalogue filters is invalid or too long.")
		}
		if value != "" {
			query.Set(name, value)
		}
	}
	if len(query) == 0 || len(query) == 1 && query.Has("before") {
		return nil, invalidQuery("Enter at least one catalogue search filter.")
	}
	return query, nil
}

func abookRead(client *abook.Client, baseURL string, run func(context.Context, *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !allowSameOrigin(w, r, baseURL) {
			return
		}
		if client == nil {
			writeProblem(w, http.StatusServiceUnavailable, &domain.Problem{
				Code: "abook_unconfigured", Message: "Configure an abook.link developer key in Settings.",
			})
			return
		}
		result, err := run(r.Context(), r)
		if err == nil {
			writeJSON(w, http.StatusOK, result)
			return
		}
		var validation *domain.Problem
		if errors.As(err, &validation) {
			writeProblem(w, http.StatusBadRequest, validation)
			return
		}
		var upstream *abook.Error
		if errors.As(err, &upstream) {
			switch upstream.Status {
			case http.StatusUnauthorized:
				writeProblem(w, http.StatusUnauthorized, &domain.Problem{
					Code: "abook_invalid_key", Message: "The abook.link developer key is invalid, expired, or revoked.",
				})
				return
			case http.StatusForbidden:
				writeProblem(w, http.StatusForbidden, &domain.Problem{
					Code: "abook_access_denied", Message: "This developer key does not have access to the abook.link catalogue.",
				})
				return
			case http.StatusTooManyRequests:
				message := "abook.link is rate limiting catalogue searches. Try again shortly."
				if upstream.RetryAfter > 0 {
					w.Header().Set("Retry-After", strconv.Itoa(upstream.RetryAfter))
					message = fmt.Sprintf("abook.link is rate limiting catalogue searches. Try again in %d seconds.", upstream.RetryAfter)
				}
				writeProblem(w, http.StatusTooManyRequests, &domain.Problem{Code: "abook_rate_limited", Message: message})
				return
			}
		}
		writeProblem(w, http.StatusBadGateway, &domain.Problem{
			Code: "abook_unavailable", Message: "Could not read the abook.link catalogue. Try again later.",
		})
	}
}
