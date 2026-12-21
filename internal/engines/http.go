package engines

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

// maxIndexerPages bounds sequential public-indexer pagination. At the indexers'
// current 25 rows per page, 40 pages contain at most 1,000 rows.
const maxIndexerPages = 40

// resultLimitExceeded reports whether paginating indexers have fetched enough
// rows to prove that the job-level cap truncates post-filter candidates. An
// exact match requires one more row or page because the indexer cannot tell the
// orchestrator whether additional matches remain.
func resultLimitExceeded(query domain.Query, results []domain.Result) bool {
	if query.MaxResults <= 0 {
		return false
	}
	matching := 0
	for _, result := range results {
		if !query.LimitGroups || slices.ContainsFunc(result.Groups, func(group string) bool {
			return slices.Contains(query.Groups, group)
		}) {
			matching++
		}
	}
	return matching > query.MaxResults
}

func readEngineHTTP(client *http.Client, request *http.Request, maxSize int64) ([]byte, error) {
	response, err := client.Do(request)
	if err != nil {
		return nil, engineHTTPFailure(request.Context(), err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		code := "http_status"
		if response.StatusCode >= 300 && response.StatusCode < 400 {
			code = "redirect"
		}
		return nil, &domain.EngineFailure{Code: code, HTTPStatus: response.StatusCode}
	}
	if response.ContentLength > maxSize {
		return nil, &domain.EngineFailure{Code: "response_too_large"}
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxSize+1))
	if err != nil {
		return nil, engineHTTPFailure(request.Context(), err)
	}
	if int64(len(body)) > maxSize {
		return nil, &domain.EngineFailure{Code: "response_too_large"}
	}
	return body, nil
}

func engineHTTPFailure(ctx context.Context, err error) *domain.EngineFailure {
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	// A transport error can contain the request URL. Keep only a known cause.
	var networkError net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return &domain.EngineFailure{Code: "transport_error", Cause: context.Canceled}
	case errors.Is(err, context.DeadlineExceeded):
		return &domain.EngineFailure{Code: "timeout", Cause: context.DeadlineExceeded}
	case errors.As(err, &networkError) && networkError.Timeout():
		return &domain.EngineFailure{Code: "timeout"}
	default:
		return &domain.EngineFailure{Code: "transport_error"}
	}
}
