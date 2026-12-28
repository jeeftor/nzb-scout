package engines

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/PuerkitoBio/goquery"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nzb"
)

type publicSelectors struct {
	rows, subject, links, checkbox, checkboxRef, poster, groups, age, size, searchForm string
}

var binSearchSelectors = publicSelectors{
	rows:        "table.result-table tr, table#r2 tr",
	subject:     "a[href*='/details/'], td:nth-child(3) span.s",
	links:       "a[href*='/details/']",
	checkbox:    "input[type=checkbox][name]",
	checkboxRef: "name",
	poster:      "a[href*='search?poster=']",
	groups:      "a[href*='search?group='], a[href*='?bg=']",
	age:         "td:last-child",
	size:        "td:nth-child(3) > div > div > span:first-child, td:nth-child(3) span.d",
	searchForm:  "form input[name=q], form[name=r]",
}

var nzbKingSelectors = publicSelectors{
	rows:        ".search-results-group .search-result, .search-results .search-result",
	subject:     ".search-subject",
	links:       "a[href*='/nzb:'], a[href*='/details:']",
	checkbox:    "input[type=checkbox][name=nzb][value]",
	checkboxRef: "value",
	poster:      ".search-poster",
	groups:      ".search-groups",
	age:         ".search-age",
	size:        ".search-subject",
	searchForm:  "form.search input[name=q]",
}

var (
	kingPunctuation = regexp.MustCompile(`(?:[. _]-[. _]|[._])+`)
	kingSize        = regexp.MustCompile(`(?i)\bsize:\s*`)
	publicSize      = regexp.MustCompile(`(?i)\b([0-9]+(?:\.[0-9]+)?)\s*(TB|GB|MB|KB|bytes|B)\b`)
	publicAge       = regexp.MustCompile(`(?i)^([0-9]{1,6})\s*(min(?:ute)?s?|h(?:our)?s?|d(?:ay)?s?|w(?:eek)?s?|months?|y(?:ear)?s?)$`)
)

// PublicIndexer searches an HTML indexer and fetches NZBs on demand.
type PublicIndexer struct {
	name, label, origin, searchPath string
	userAgent                       string
	selectors                       publicSelectors
	client                          *http.Client
	username, password              string
	authMu                          sync.Mutex
	authenticated                   bool
}

// NewBinSearch creates a BinSearch adapter for the public HTTPS origin.
func NewBinSearch(userAgent string) *PublicIndexer {
	return &PublicIndexer{
		name: "binsearch", label: "BinSearch", origin: "https://binsearch.info", searchPath: "/search",
		userAgent: userAgent, selectors: binSearchSelectors, client: publicHTTPClient(),
	}
}

// NewNZBKing creates an NZBKing adapter for the canonical HTTPS origin.
func NewNZBKing(userAgent, username, password string) *PublicIndexer {
	client := publicHTTPClient()
	client.Jar = newNZBKingCookieJar()
	return &PublicIndexer{
		name: "nzbking", label: "NZBKing", origin: "https://www.nzbking.com", searchPath: "/",
		userAgent: userAgent, selectors: nzbKingSelectors, client: client, username: username, password: password,
	}
}

func publicHTTPClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// Name returns the engine name exposed through the API.
func (index *PublicIndexer) Name() string { return index.name }

// Validate checks that the query supplies a usable header for the indexer.
func (index *PublicIndexer) Validate(query domain.Query) error {
	if index.name == "nzbking" && (index.username == "" || index.password == "") {
		return fmt.Errorf("%s requires account credentials", index.label)
	}
	if index.searchTerm(query.Header) == "" {
		return fmt.Errorf("%s requires a header", index.label)
	}
	return nil
}

func (index *PublicIndexer) searchTerm(header string) string {
	if index.name == "nzbking" {
		header = kingPunctuation.ReplaceAllString(header, " ")
	}
	return strings.TrimSpace(header)
}

// Search returns candidates in the indexer's result order without fetching their NZBs.
func (index *PublicIndexer) Search(ctx context.Context, query domain.Query, progress func(int64, int64)) ([]domain.Result, error) {
	results, err := index.searchOnce(ctx, query, progress)
	if !errors.Is(err, errNZBKingSignedOut) {
		return results, err
	}
	index.discardNZBKingSession()
	results, err = index.searchOnce(ctx, query, progress)
	if errors.Is(err, errNZBKingSignedOut) {
		return nil, &domain.EngineFailure{Code: "authentication_failed"}
	}
	return results, err
}

func (index *PublicIndexer) searchOnce(ctx context.Context, query domain.Query, _ func(int64, int64)) ([]domain.Result, error) {
	if err := index.Validate(query); err != nil {
		return nil, err
	}
	params := url.Values{"q": {index.searchTerm(query.Header)}}
	if index.name == "binsearch" && query.LimitGroups {
		params["group"] = query.Groups
	}
	var results []domain.Result
	seen := make(map[string]struct{})
	now := time.Now().UTC()
	for page := 0; page < maxIndexerPages; page++ {
		if page > 0 {
			params.Set("page", strconv.Itoa(page))
		}
		body, err := index.get(ctx, index.searchPath+"?"+params.Encode(), "text/html", maxSearchSize)
		if err != nil {
			return nil, err
		}
		document, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
		if err != nil {
			return nil, &domain.EngineFailure{Code: "unrecognized_page"}
		}
		if index.name == "nzbking" && nzbKingSignedOutDocument(document) {
			return nil, errNZBKingSignedOut
		}
		matches, err := index.parseResults(ctx, document, seen, now)
		if err != nil {
			return nil, err
		}
		if len(matches) == 0 && !index.isMiss(document) {
			return nil, &domain.EngineFailure{Code: "unrecognized_page"}
		}
		results = append(results, matches...)
		if index.name != "binsearch" || !binSearchHasNextPage(document) ||
			(resultLimitExceeded(query, results)) {
			break
		}
	}
	return results, nil
}

func (index *PublicIndexer) parseResults(ctx context.Context, document *goquery.Document, seen map[string]struct{}, now time.Time) ([]domain.Result, error) {
	var results []domain.Result
	for _, row := range document.Find(index.selectors.rows).EachIter() {
		if err := ctx.Err(); err != nil {
			return nil, engineHTTPFailure(ctx, err)
		}
		ref := index.resultRef(row)
		subject := index.resultSubject(row)
		if _, ok := seen[ref]; ref == "" || subject == "" || ok {
			continue
		}
		seen[ref] = struct{}{}
		result := domain.Result{
			Engines:  []string{index.name},
			Ref:      ref,
			Subject:  subject,
			Poster:   strings.TrimSpace(row.Find(index.selectors.poster).First().Text()),
			Size:     index.resultSize(row),
			PostedAt: parsePublicAge(now, strings.TrimSpace(row.Find(index.selectors.age).First().Text())),
			Groups:   make([]string, 0),
		}
		for _, selection := range row.Find(index.selectors.groups).EachIter() {
			groups := strings.FieldsFunc(selection.Text(), func(char rune) bool { return char == ',' || unicode.IsSpace(char) })
			result.Groups = append(result.Groups, groups...)
		}
		results = append(results, result)
	}
	return results, nil
}

func binSearchHasNextPage(document *goquery.Document) bool {
	return document.Find(`ul[aria-label="Pagination"] li.next a[aria-disabled="false"]`).Length() > 0
}

func (index *PublicIndexer) isMiss(document *goquery.Document) bool {
	if document.Find(index.selectors.searchForm).Length() == 0 ||
		!strings.Contains(strings.ToLower(document.Find("title").Text()), index.name) {
		return false
	}
	body := strings.ToLower(strings.Join(strings.Fields(document.Find("body").Text()), " "))
	if index.name == "nzbking" {
		return strings.Contains(body, "your search criteria did not match any documents")
	}
	if strings.Contains(body, "no results in most popular groups") || strings.Contains(body, "no results in other groups") {
		return true
	}
	rows := document.Find(`form[action="/nzb"] table.result-table tbody > tr`)
	headers := rows.ChildrenFiltered("th")
	return rows.Length() == 1 && rows.Children().Length() == headers.Length() &&
		headers.Length() >= 2 &&
		strings.EqualFold(strings.TrimSpace(headers.Eq(-2).Text()), "Subject") &&
		strings.EqualFold(strings.TrimSpace(headers.Last().Text()), "Age")
}

func (index *PublicIndexer) resultSubject(row *goquery.Selection) string {
	selection := row.Find(index.selectors.subject).First()
	if index.name == "binsearch" {
		return strings.TrimSpace(selection.Text())
	}
	var subject strings.Builder
	for _, node := range selection.Contents().EachIter() {
		if node.Is("br") || node.Is("a") {
			break
		}
		subject.WriteString(node.Text())
	}
	return strings.TrimSpace(subject.String())
}

func (index *PublicIndexer) resultSize(row *goquery.Selection) int64 {
	value := row.Find(index.selectors.size).First().Text()
	if index.name == "nzbking" {
		parts := kingSize.Split(value, -1)
		if len(parts) < 2 {
			return 0
		}
		value = parts[len(parts)-1]
	}
	return parsePublicSize(value)
}

func (index *PublicIndexer) resultRef(row *goquery.Selection) string {
	if ref, ok := row.Find(index.selectors.checkbox).First().Attr(index.selectors.checkboxRef); ok {
		if collectionID.MatchString(ref) {
			return ref
		}
		return ""
	}
	for _, link := range row.Find(index.selectors.links).EachIter() {
		href, _ := link.Attr("href")
		// Validate the source before extracting the ID. Fetch uses a fixed origin and path.
		path, err := url.Parse(strings.TrimPrefix(href, index.origin))
		if err != nil || path.Scheme != "" || path.Host != "" || path.RawQuery != "" || path.Fragment != "" {
			continue
		}
		ref := strings.TrimPrefix(path.EscapedPath(), "/details/")
		if index.name == "nzbking" {
			ref = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(path.EscapedPath(), "/nzb:"), "/details:"), "/")
		}
		if collectionID.MatchString(ref) {
			return ref
		}
	}
	return ""
}

func parsePublicSize(value string) int64 {
	match := publicSize.FindStringSubmatch(value)
	if match == nil {
		return 0
	}
	size, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return 0
	}
	switch strings.ToUpper(match[2]) {
	case "KB":
		size *= 1e3
	case "MB":
		size *= 1e6
	case "GB":
		size *= 1e9
	case "TB":
		size *= 1e12
	}
	if size >= 1<<63 {
		return 0
	}
	return int64(size)
}

func parsePublicAge(now time.Time, value string) time.Time {
	match := publicAge.FindStringSubmatch(value)
	if match == nil {
		return time.Time{}
	}
	count, _ := strconv.Atoi(match[1])
	unit := strings.ToLower(match[2])
	var posted time.Time
	switch unit[0] {
	case 'm':
		if strings.HasPrefix(unit, "min") {
			posted = now.Add(-time.Duration(count) * time.Minute)
		} else {
			posted = now.AddDate(0, -count, 0)
		}
	case 'h':
		posted = now.Add(-time.Duration(count) * time.Hour)
	case 'd':
		posted = now.AddDate(0, 0, -count)
	case 'w':
		posted = now.AddDate(0, 0, -count*7)
	case 'y':
		posted = now.AddDate(-count, 0, 0)
	}
	if posted.Year() < 1970 {
		return time.Time{}
	}
	return posted
}

// FetchNZB downloads the selected release descriptor using its validated reference.
func (index *PublicIndexer) FetchNZB(ctx context.Context, result domain.Result) ([]byte, error) {
	body, err := index.fetchNZBOnce(ctx, result)
	if !errors.Is(err, errNZBKingSignedOut) {
		return body, err
	}
	index.discardNZBKingSession()
	body, err = index.fetchNZBOnce(ctx, result)
	if errors.Is(err, errNZBKingSignedOut) {
		return nil, &domain.EngineFailure{Code: "authentication_failed"}
	}
	return body, err
}

func (index *PublicIndexer) fetchNZBOnce(ctx context.Context, result domain.Result) ([]byte, error) {
	if !collectionID.MatchString(result.Ref) {
		return nil, fmt.Errorf("invalid %s collection ID", index.label)
	}
	path := "/nzb?" + (url.Values{result.Ref: {"on"}}).Encode()
	if index.name == "nzbking" {
		path = "/nzb:" + result.Ref + "/"
	}
	body, err := index.get(ctx, path, "application/x-nzb", nzb.MaxSize)
	if err == nil && index.name == "nzbking" && nzbKingSignedOutBody(body) {
		return nil, errNZBKingSignedOut
	}
	return body, err
}

func (index *PublicIndexer) get(ctx context.Context, path, accept string, maxSize int64) ([]byte, error) {
	if err := index.ensureNZBKingSignedIn(ctx); err != nil {
		return nil, err
	}
	return index.getOnce(ctx, path, accept, maxSize)
}

func (index *PublicIndexer) getOnce(ctx context.Context, path, accept string, maxSize int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, index.origin+path, nil)
	if err != nil {
		return nil, engineHTTPFailure(ctx, err)
	}
	request.Header.Set("Accept", accept)
	request.Header.Set("User-Agent", index.userAgent)
	return readEngineHTTP(index.client, request, maxSize)
}
