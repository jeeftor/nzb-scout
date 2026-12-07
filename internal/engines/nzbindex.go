// Package engines implements Usenet search adapters.
package engines

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nzb"
)

const (
	nzbIndexOrigin = "https://nzbindex.com"
	maxSearchSize  = 8 << 20
)

// Collection IDs are opaque, but need to fit safely in one URL path segment.
var collectionID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// NZBIndex searches the public NZBIndex collection API and fetches NZBs by ID.
type NZBIndex struct {
	baseURL   string
	userAgent string
	client    *http.Client
}

// NewNZBIndex creates an adapter which only requests URLs on the public origin.
func NewNZBIndex(userAgent string) *NZBIndex {
	return &NZBIndex{
		baseURL:   nzbIndexOrigin,
		userAgent: userAgent,
		client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}
}

// Name returns the engine name exposed through the API.
func (*NZBIndex) Name() string {
	return "nzbindex"
}

// Validate reports whether the query supplies a search header.
func (*NZBIndex) Validate(query domain.Query) error {
	if strings.TrimSpace(query.Header) == "" {
		return errors.New("NZBIndex requires a header")
	}
	return nil
}

type indexCollection struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Poster    string   `json:"poster"`
	Posted    *int64   `json:"posted"`
	Size      int64    `json:"size"`
	FileCount int      `json:"fileCount"`
	Complete  bool     `json:"complete"`
	Groups    []string `json:"groups"`
}

// Search returns collection candidates in the indexer's result order.
func (index *NZBIndex) Search(ctx context.Context, query domain.Query, _ func(int64, int64)) ([]domain.Result, error) {
	if err := index.Validate(query); err != nil {
		return nil, err
	}
	params := url.Values{"q": {query.Header}}
	for _, group := range query.Groups {
		params.Add("groups", group)
	}
	body, err := index.get(ctx, "/api/search?"+params.Encode(), "application/json", maxSearchSize)
	if err != nil {
		return nil, err
	}

	var response struct {
		Error bool `json:"error"`
		Data  *struct {
			Content []indexCollection `json:"content"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, errors.New("NZBIndex returned an invalid search response")
	}
	if response.Error {
		return nil, errors.New("NZBIndex rejected the search")
	}
	if response.Data == nil || response.Data.Content == nil {
		return nil, errors.New("NZBIndex search response is missing its result list")
	}

	results := make([]domain.Result, 0, len(response.Data.Content))
	for _, match := range response.Data.Content {
		if !collectionID.MatchString(match.ID) {
			continue
		}
		result := domain.Result{
			Engines: []string{index.Name()},
			Subject: match.Name,
			Poster:  match.Poster,
			Size:    match.Size,
			Files:   match.FileCount,
			Groups:  match.Groups,
			Ref:     match.ID,
		}
		if match.Posted != nil {
			result.PostedAt = time.Unix(*match.Posted, 0).UTC()
		}
		if match.Complete {
			complete := float64(100)
			result.Complete = &complete
		}
		results = append(results, result)
	}
	if len(results) == 0 && len(response.Data.Content) != 0 {
		return nil, errors.New("NZBIndex search returned no valid collection IDs")
	}
	return results, nil
}

// FetchNZB downloads one collection's archive descriptor.
func (index *NZBIndex) FetchNZB(ctx context.Context, result domain.Result) ([]byte, error) {
	if !collectionID.MatchString(result.Ref) {
		return nil, errors.New("invalid NZBIndex collection ID")
	}
	return index.get(ctx, "/api/download/"+result.Ref+".nzb", "application/x-nzb", nzb.MaxSize)
}

func (index *NZBIndex) get(ctx context.Context, path, accept string, maxSize int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, index.baseURL+path, nil)
	if err != nil {
		return nil, errors.New("could not build NZBIndex request")
	}
	request.Header.Set("Accept", accept)
	request.Header.Set("User-Agent", index.userAgent)
	response, err := index.client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("NZBIndex request failed: %w", ctx.Err())
		}
		// A transport error can include the request URL and search query.
		return nil, errors.New("NZBIndex request failed")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("NZBIndex returned HTTP %d", response.StatusCode)
	}
	if response.ContentLength > maxSize {
		return nil, errors.New("NZBIndex response exceeds the size limit")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxSize+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("NZBIndex response interrupted: %w", ctx.Err())
		}
		return nil, errors.New("could not read NZBIndex response")
	}
	if int64(len(body)) > maxSize {
		return nil, errors.New("NZBIndex response exceeds the size limit")
	}
	return body, nil
}
