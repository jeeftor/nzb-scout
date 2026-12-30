package engines

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nzb"
)

const (
	// ProwlarrPrefix starts the engine name of every synced Prowlarr indexer.
	ProwlarrPrefix = "prowlarr-"
	// prowlarrLimit is one page. Further pages would spend more indexer API hits.
	prowlarrLimit     = 100
	prowlarrKeyHeader = "X-Api-Key"
	maxProwlarrName   = 64
)

// Prowlarr reads the indexers of one Prowlarr instance. The API key is sent only
// as a header to that instance.
type Prowlarr struct {
	base      url.URL
	apiKey    string
	userAgent string
	client    *http.Client
}

// ProwlarrIndexer is an enabled Usenet indexer configured in Prowlarr.
type ProwlarrIndexer struct {
	ID   int
	Name string
}

// NewProwlarr creates a client for an HTTP or HTTPS Prowlarr URL, including any URL base.
func NewProwlarr(baseURL, apiKey, userAgent string) (*Prowlarr, error) {
	base, err := url.Parse(baseURL)
	if err != nil || base.Hostname() == "" || (base.Scheme != "http" && base.Scheme != "https") ||
		base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return nil, errors.New("configure a valid Prowlarr HTTP URL")
	}
	client := &http.Client{}
	client.CheckRedirect = func(request *http.Request, via []*http.Request) error {
		// Prowlarr redirects Usenet downloads to the indexer. Follow them, but
		// never hand the Prowlarr key to another host.
		if len(via) > 3 || !strings.HasSuffix(via[0].URL.Path, "/download") {
			return http.ErrUseLastResponse
		}
		if request.URL.Scheme != base.Scheme || request.URL.Host != base.Host {
			request.Header.Del(prowlarrKeyHeader)
			request.Header.Del("Referer")
		}
		return nil
	}
	return &Prowlarr{base: *base, apiKey: apiKey, userAgent: userAgent, client: client}, nil
}

// Indexers lists the enabled Usenet indexers, ordered as Prowlarr returns them.
func (p *Prowlarr) Indexers(ctx context.Context) ([]ProwlarrIndexer, error) {
	body, err := p.get(ctx, p.base.JoinPath("api", "v1", "indexer"), nil, "application/json", maxSearchSize)
	if err != nil {
		return nil, err
	}
	var listed []struct {
		ID       int    `json:"id"`
		Name     string `json:"name"`
		Enable   bool   `json:"enable"`
		Protocol string `json:"protocol"`
	}
	if err := json.Unmarshal(body, &listed); err != nil || listed == nil {
		return nil, &domain.EngineFailure{Code: "invalid_response"}
	}
	indexers := []ProwlarrIndexer{}
	for _, entry := range listed {
		if entry.ID > 0 && entry.Enable && strings.EqualFold(entry.Protocol, "usenet") {
			indexers = append(indexers, ProwlarrIndexer{ID: entry.ID, Name: entry.Name})
		}
	}
	return indexers, nil
}

// Engines returns one search engine per indexer, with names that are safe in
// URLs and comma-separated engine lists.
func (p *Prowlarr) Engines(indexers []ProwlarrIndexer) []*ProwlarrEngine {
	seen := make(map[string]bool)
	list := make([]*ProwlarrEngine, 0, len(indexers))
	for _, indexer := range indexers {
		slug := strings.Trim(strings.Map(func(char rune) rune {
			if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '.' || char == '_' {
				return char
			}
			return '-'
		}, indexer.Name), "-")
		if len(slug) > maxProwlarrName {
			slug = slug[:maxProwlarrName]
		}
		if slug == "" || seen[strings.ToLower(slug)] {
			slug = strings.TrimPrefix(slug+"-"+strconv.Itoa(indexer.ID), "-")
		}
		seen[strings.ToLower(slug)] = true
		list = append(list, &ProwlarrEngine{prowlarr: p, id: indexer.ID, name: ProwlarrPrefix + slug})
	}
	return list
}

// ProwlarrEngine searches one indexer through Prowlarr's Newznab endpoint.
type ProwlarrEngine struct {
	prowlarr *Prowlarr
	id       int
	name     string
}

// Name returns the engine name exposed through the API.
func (engine *ProwlarrEngine) Name() string { return engine.name }

// Validate reports whether the query supplies a search header.
func (engine *ProwlarrEngine) Validate(query domain.Query) error {
	if strings.TrimSpace(query.Header) == "" {
		return errors.New("a Prowlarr indexer requires a header")
	}
	return nil
}

type newznabFeed struct {
	XMLName     xml.Name
	Code        string `xml:"code,attr"`
	Description string `xml:"description,attr"`
	Items       []struct {
		Title     string `xml:"title"`
		PubDate   string `xml:"pubDate"`
		Size      int64  `xml:"size"`
		Enclosure struct {
			URL string `xml:"url,attr"`
		} `xml:"enclosure"`
		Attributes []struct {
			Name  string `xml:"name,attr"`
			Value string `xml:"value,attr"`
		} `xml:"attr"`
	} `xml:"channel>item"`
}

// Search returns up to one page of the indexer's candidates.
func (engine *ProwlarrEngine) Search(ctx context.Context, query domain.Query, _ func(int64, int64)) ([]domain.Result, error) {
	if err := engine.Validate(query); err != nil {
		return nil, err
	}
	endpoint := engine.prowlarr.base.JoinPath(strconv.Itoa(engine.id), "api")
	params := url.Values{"t": {"search"}, "q": {strings.TrimSpace(query.Header)}, "limit": {strconv.Itoa(prowlarrLimit)}}
	body, err := engine.prowlarr.get(ctx, endpoint, params, "application/rss+xml", maxSearchSize)
	if err != nil {
		return nil, err
	}
	var feed newznabFeed
	if err := xml.Unmarshal(body, &feed); err != nil || feed.XMLName.Local != "rss" {
		return nil, &domain.EngineFailure{Code: "invalid_response"}
	}
	results := make([]domain.Result, 0, len(feed.Items))
	for _, item := range feed.Items {
		ref := prowlarrRef(item.Enclosure.URL)
		if ref == "" || item.Title == "" || !utf8.ValidString(item.Title) {
			continue
		}
		result := domain.Result{
			Engines: []string{engine.name}, Ref: ref, Subject: item.Title,
			Size: max(item.Size, 0), Groups: []string{},
		}
		if posted, err := time.Parse(time.RFC1123Z, item.PubDate); err == nil {
			result.PostedAt = posted.UTC()
		}
		for _, attribute := range item.Attributes {
			switch attribute.Name {
			case "files":
				result.Files, _ = strconv.Atoi(attribute.Value)
			case "poster":
				result.Poster = attribute.Value
			case "group":
				result.Groups = append(result.Groups, attribute.Value)
			}
		}
		results = append(results, result)
	}
	if len(results) == 0 && len(feed.Items) != 0 {
		return nil, &domain.EngineFailure{Code: "invalid_response"}
	}
	return results, nil
}

// prowlarrRef keeps the download parameters of a proxy link and drops the API key
// and address, so neither is saved with a result.
func prowlarrRef(link string) string {
	parsed, err := url.Parse(link)
	if err != nil {
		return ""
	}
	values := parsed.Query()
	if values.Get("link") == "" || values.Get("file") == "" {
		return ""
	}
	return url.Values{"link": {values.Get("link")}, "file": {values.Get("file")}}.Encode()
}

// FetchNZB downloads a result through Prowlarr so that its grab limits apply.
func (engine *ProwlarrEngine) FetchNZB(ctx context.Context, result domain.Result) ([]byte, error) {
	params, err := url.ParseQuery(result.Ref)
	if err != nil || params.Get("link") == "" {
		return nil, errors.New("invalid Prowlarr download reference")
	}
	endpoint := engine.prowlarr.base.JoinPath(strconv.Itoa(engine.id), "download")
	return engine.prowlarr.get(ctx, endpoint, params, "application/x-nzb", nzb.MaxSize)
}

func (p *Prowlarr) get(ctx context.Context, endpoint *url.URL, params url.Values, accept string, maxSize int64) ([]byte, error) {
	endpoint.RawQuery = params.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, engineHTTPFailure(ctx, err)
	}
	request.Header.Set("Accept", accept)
	request.Header.Set("User-Agent", p.userAgent)
	request.Header.Set(prowlarrKeyHeader, p.apiKey)
	return readEngineHTTP(p.client, request, maxSize)
}
