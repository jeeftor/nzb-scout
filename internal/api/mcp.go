package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jeeftor/nzb-scout/internal/abook"
	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/headerarchive"
	"github.com/jeeftor/nzb-scout/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// mcpServerName identifies this service to MCP clients.
const mcpServerName = "nzb-scout"

// mountMCP serves the read-only MCP endpoint beside /api/v1. It inherits the
// REST trust model: no credentials of its own, reachable only on the trusted
// LAN or through an authenticating reverse proxy. Cross-origin browser POSTs
// are rejected; non-browser clients send no Origin header.
func mountMCP(mux *http.ServeMux, database *store.Store, opts Options, logger *slog.Logger) {
	server := newMCPServer(mcpDeps{database: database, options: opts, logger: logger})
	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{
			Stateless: true,
			Logger:    logger,
		},
	)
	protected := http.NewCrossOriginProtection().Handler(handler)
	mux.Handle("POST /mcp", protected)
	mux.Handle("GET /mcp", protected)
}

// mcpDeps carries the read-only dependencies the MCP tools need.
type mcpDeps struct {
	database *store.Store
	options  Options
	abook    abookCatalogue
	logger   *slog.Logger
}

// abookCatalogue is the catalogue read the abook_search tool needs.
type abookCatalogue interface {
	Books(ctx context.Context, query url.Values) (abook.Page, error)
}

// newMCPServer registers the four read-only tools. No tool may start a
// search, archive run, or download send.
func newMCPServer(deps mcpDeps) *mcp.Server {
	if deps.abook == nil && deps.options.Abook != nil {
		deps.abook = deps.options.Abook
	}
	server := mcp.NewServer(&mcp.Implementation{
		Name:    mcpServerName,
		Title:   "nzb-scout",
		Version: deps.options.Version.Version,
	}, nil)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "header_search",
		Description: "Search saved archived Usenet headers by literal subject text in the local header index. Returns up to 50 matches at the newest archived article positions, with subject, poster, and post time. Read-only: does not contact the NNTP provider or start any job.",
	}, deps.headerSearch)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "abook_search",
		Description: "Search the abook.link audiobook catalogue by title, author, narrator, series, or board. Returns discussion links and release metadata. Read-only. Requires a configured abook.link developer key.",
	}, deps.abookSearch)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "archive_status",
		Description: "Report the header archive run state, saved coverage, and failed ranges for a provider and newsgroup. Read-only: does not start, resume, or modify an archive run.",
	}, deps.archiveStatus)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "job_status",
		Description: "Report the state of a search job by ID: queued/running/finished status, per-engine outcomes, result count, and any send or error outcome. Read-only: does not change the job.",
	}, deps.jobStatus)
	return server
}

type headerSearchArgs struct {
	Provider string `json:"provider" jsonschema:"NNTP provider name, as listed by the providers settings"`
	Group    string `json:"group" jsonschema:"newsgroup to search, saved under the direct search engine"`
	Needle   string `json:"needle" jsonschema:"literal subject text to find, up to 512 characters"`
	Limit    int    `json:"limit,omitempty" jsonschema:"maximum matches to return; defaults to and cannot exceed 50"`
}

func (d mcpDeps) headerSearch(ctx context.Context, _ *mcp.CallToolRequest, args headerSearchArgs) (*mcp.CallToolResult, headerarchive.IndexMatches, error) {
	var empty headerarchive.IndexMatches
	index := d.options.HeaderIndex
	if index == nil {
		return nil, empty, errors.New("the header index is disabled. Set NZBSCOUT_HEADER_ARCHIVE_DIR to enable it.")
	}
	if !d.savedArchiveGroup(args.Group) {
		return nil, empty, errors.New("choose a newsgroup saved under the direct search engine in Settings.")
	}
	if err := d.providerError(args.Provider); err != nil {
		return nil, empty, err
	}
	needle := strings.TrimSpace(args.Needle)
	if needle == "" || len(needle) > 512 {
		return nil, empty, errors.New("enter a header search string of 1 to 512 characters.")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	result, err := index.Search(ctx, args.Provider, args.Group, needle)
	if err != nil {
		if d.logger != nil {
			d.logger.DebugContext(ctx, "MCP header search failed", "error", err)
		}
		return nil, empty, fmt.Errorf("could not search the local header index: %w", err)
	}
	if args.Limit > 0 && args.Limit < len(result.Matches) {
		result.Matches = result.Matches[:args.Limit]
		result.HasMore = true
	}
	return nil, result, nil
}

type abookSearchArgs struct {
	Title    string `json:"title,omitempty" jsonschema:"book title text"`
	Author   string `json:"author,omitempty" jsonschema:"author name"`
	Narrator string `json:"narrator,omitempty" jsonschema:"narrator name"`
	Series   string `json:"series,omitempty" jsonschema:"series name"`
	Board    string `json:"board,omitempty" jsonschema:"release board slug"`
	Before   string `json:"before,omitempty" jsonschema:"opaque cursor from a previous search's nextBefore for the next page"`
}

// abookRelease flattens one catalogue item for tool output. The upstream
// Board type is recursive and cannot be described as a JSON schema.
type abookRelease struct {
	ID        string `json:"id"`
	URL       string `json:"url"`
	Subject   string `json:"subject"`
	CreatedAt string `json:"createdAt,omitempty"`
	Board     string `json:"board,omitempty"`
	Title     string `json:"title,omitempty"`
	Author    string `json:"author,omitempty"`
	Narrator  string `json:"narrator,omitempty"`
	Series    string `json:"series,omitempty"`
	Year      string `json:"year,omitempty"`
}

// abookSearchResult is one page of catalogue results.
type abookSearchResult struct {
	Items      []abookRelease `json:"items"`
	NextBefore string         `json:"nextBefore,omitempty"`
}

func abookBoardPath(board *abook.Board) string {
	var parts []string
	for current := board; current != nil; current = current.Child {
		if current.Slug != "" {
			parts = append(parts, current.Slug)
		} else if current.Name != "" {
			parts = append(parts, current.Name)
		}
	}
	return strings.Join(parts, " / ")
}

func (d mcpDeps) abookSearch(ctx context.Context, _ *mcp.CallToolRequest, args abookSearchArgs) (*mcp.CallToolResult, abookSearchResult, error) {
	var empty abookSearchResult
	client := d.abook
	if client == nil {
		return nil, empty, errors.New("the abook.link catalogue is not configured. Add a developer key in Settings.")
	}
	values := url.Values{}
	for name, value := range map[string]string{
		"title": args.Title, "author": args.Author, "narrator": args.Narrator,
		"series": args.Series, "board": args.Board, "before": args.Before,
	} {
		if strings.TrimSpace(value) != "" {
			values.Set(name, value)
		}
	}
	query, err := abookFilters(values)
	if err != nil {
		var problem *domain.Problem
		if errors.As(err, &problem) {
			return nil, empty, errors.New(problem.Message)
		}
		return nil, empty, err
	}
	page, err := client.Books(ctx, query)
	if err != nil {
		var upstream *abook.Error
		if errors.As(err, &upstream) {
			switch upstream.Status {
			case http.StatusUnauthorized:
				return nil, empty, errors.New("the abook.link developer key is invalid, expired, or revoked. Update it in Settings.")
			case http.StatusForbidden:
				return nil, empty, errors.New("the abook.link developer key does not have catalogue access.")
			case http.StatusTooManyRequests:
				if upstream.RetryAfter > 0 {
					return nil, empty, fmt.Errorf("abook.link is rate limiting catalogue searches. Try again in %d seconds.", upstream.RetryAfter)
				}
				return nil, empty, errors.New("abook.link is rate limiting catalogue searches. Try again shortly.")
			}
		}
		if d.logger != nil {
			d.logger.DebugContext(ctx, "MCP abook search failed", "error", err)
		}
		return nil, empty, errors.New("could not read the abook.link catalogue. Try again later or check the server logs.")
	}
	result := abookSearchResult{Items: []abookRelease{}}
	for _, item := range page.Items {
		release := abookRelease{
			ID: string(item.ID), URL: item.URL, Subject: item.Subject,
			CreatedAt: item.CreatedAt, Board: abookBoardPath(item.Board),
		}
		if item.Book != nil {
			release.Title = item.Book.Title
			release.Author = item.Book.Author
			release.Narrator = item.Book.Narrator
			release.Series = item.Book.Series
			release.Year = string(item.Book.Year)
		}
		result.Items = append(result.Items, release)
	}
	if page.NextBefore != nil {
		result.NextBefore = string(*page.NextBefore)
	}
	return nil, result, nil
}

type archiveStatusArgs struct {
	Provider string `json:"provider" jsonschema:"NNTP provider name that created the archive"`
	Group    string `json:"group" jsonschema:"archived newsgroup"`
}

// coverageRange reports one saved article span. Positions serialize as
// strings because article positions can exceed JavaScript's safe integer
// range, matching the archive API.
type coverageRange struct {
	First string `json:"first"`
	Last  string `json:"last"`
}

// archiveCoverage summarizes the saved chunks for one dataset.
type archiveCoverage struct {
	ChunkCount       int64           `json:"chunkCount"`
	CoveredPositions int64           `json:"coveredPositions"`
	StoredBytes      int64           `json:"storedBytes"`
	SavedRangeCount  int             `json:"savedRangeCount"`
	SavedRanges      []coverageRange `json:"savedRanges,omitempty"`
}

type archiveStatusResult struct {
	Provider      string                    `json:"provider"`
	Group         string                    `json:"group"`
	Run           headerarchive.Status      `json:"run"`
	Coverage      *archiveCoverage          `json:"coverage,omitempty"`
	CoverageError string                    `json:"coverageError,omitempty"`
	Index         *headerarchive.IndexStats `json:"index,omitempty"`
}

// maxCoverageRanges bounds the saved-range list in tool output.
const maxCoverageRanges = 20

func (d mcpDeps) archiveStatus(ctx context.Context, _ *mcp.CallToolRequest, args archiveStatusArgs) (*mcp.CallToolResult, archiveStatusResult, error) {
	result := archiveStatusResult{Provider: args.Provider, Group: args.Group}
	pilot := d.options.HeaderArchive
	if pilot == nil {
		return nil, result, errors.New("the header archive is disabled. Set NZBSCOUT_HEADER_ARCHIVE_DIR to enable it.")
	}
	if !d.savedArchiveGroup(args.Group) {
		return nil, result, errors.New("choose a newsgroup saved under the direct search engine in Settings.")
	}
	if err := d.providerError(args.Provider); err != nil {
		return nil, result, err
	}
	result.Run = pilot.Status(args.Provider, args.Group)

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if inventory, err := pilot.Inventory(ctx); err != nil {
		result.CoverageError = "could not read the archive coverage. Check the archive mount and server logs."
		if d.logger != nil {
			d.logger.DebugContext(ctx, "MCP archive coverage unavailable", "error", err)
		}
	} else {
		for _, dataset := range inventory.Datasets {
			if dataset.Provider == args.Provider && dataset.Group == args.Group {
				coverage := &archiveCoverage{
					ChunkCount:       dataset.ChunkCount,
					CoveredPositions: dataset.CoveredPositions,
					StoredBytes:      dataset.StoredBytes,
					SavedRangeCount:  len(dataset.SavedRanges),
				}
				for _, saved := range dataset.SavedRanges {
					if len(coverage.SavedRanges) == maxCoverageRanges {
						break
					}
					coverage.SavedRanges = append(coverage.SavedRanges, coverageRange{
						First: strconv.FormatInt(saved.First, 10),
						Last:  strconv.FormatInt(saved.Last, 10),
					})
				}
				result.Coverage = coverage
				break
			}
		}
	}
	if index := d.options.HeaderIndex; index != nil {
		if stats, err := index.Status(ctx, args.Provider, args.Group); err == nil {
			result.Index = &stats.IndexStats
		}
	}
	return nil, result, nil
}

type jobStatusArgs struct {
	JobID string `json:"jobId" jsonschema:"search job ID returned when the job was created"`
}

type jobStatusResult struct {
	ID          string                        `json:"id"`
	Status      string                        `json:"status"`
	CreatedAt   time.Time                     `json:"createdAt"`
	FinishedAt  *time.Time                    `json:"finishedAt,omitempty"`
	Engines     map[string]domain.EngineState `json:"engines"`
	ResultCount int                           `json:"resultCount"`
	Hit         *domain.Hit                   `json:"hit,omitempty"`
	Send        *domain.SendOutcome           `json:"send,omitempty"`
	Error       *domain.Problem               `json:"error,omitempty"`
}

func (d mcpDeps) jobStatus(ctx context.Context, _ *mcp.CallToolRequest, args jobStatusArgs) (*mcp.CallToolResult, jobStatusResult, error) {
	var empty jobStatusResult
	if d.database == nil {
		return nil, empty, errors.New("the job store is unavailable.")
	}
	id := strings.TrimSpace(args.JobID)
	if id == "" || len(id) > 256 {
		return nil, empty, errors.New("provide a valid job ID.")
	}
	readJob := d.database.GetJob
	if d.options.Search != nil {
		readJob = d.options.Search.Job
	}
	job, err := readJob(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, empty, fmt.Errorf("no job with ID %q exists. Job IDs come from search responses or the history page.", id)
	}
	if err != nil {
		if d.logger != nil {
			d.logger.DebugContext(ctx, "MCP job status failed", "error", err)
		}
		return nil, empty, errors.New("could not read the job from the state database. Check the server logs.")
	}
	return nil, jobStatusResult{
		ID:          job.ID,
		Status:      job.Status,
		CreatedAt:   job.CreatedAt,
		FinishedAt:  job.FinishedAt,
		Engines:     job.Engines,
		ResultCount: len(job.Results),
		Hit:         job.Hit,
		Send:        job.Send,
		Error:       job.Error,
	}, nil
}

// savedArchiveGroup mirrors the REST rule: only groups saved under the direct
// search engine may be queried.
func (d mcpDeps) savedArchiveGroup(group string) bool {
	if group == "" || d.options.Config == nil {
		return false
	}
	return slices.ContainsFunc(d.options.Config.Engines, func(engine config.Engine) bool {
		return engine.Name == "directsearch" && slices.Contains(engine.Groups, group)
	})
}

// providerError mirrors the REST provider checks: the provider must be
// configured and enabled.
func (d mcpDeps) providerError(name string) error {
	provider, exists := d.options.Providers[name]
	if !exists {
		return fmt.Errorf("the NNTP provider %q was not found. Check the configured provider names.", name)
	}
	if provider == nil {
		return fmt.Errorf("the NNTP provider %q is disabled. Check its connection settings.", name)
	}
	return nil
}
