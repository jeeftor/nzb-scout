// Package domain defines shared search, result, and handoff data.
package domain

import (
	"regexp"
	"time"
)

var sourceBoardSlug = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidSourceBoard checks that a value is safe to use in an abook.link forum URL.
func ValidSourceBoard(slug string) bool {
	return len(slug) <= 128 && sourceBoardSlug.MatchString(slug)
}

// DefaultDirectWorkers and MaxDirectWorkers bound local archive readers.
// MaxSearchResults bounds the optional job result cap.
const (
	DefaultDirectWorkers = 4
	MaxDirectWorkers     = 8
	MaxSearchResults     = 10000
)

// Query specifies a header search. The archive password is private to the job.
type Query struct {
	Header        string   `json:"header"`
	Title         string   `json:"title"`
	Password      string   `json:"-"`
	Groups        []string `json:"groups,omitempty"`
	Date          string   `json:"date,omitempty"`
	Engines       []string `json:"engines,omitempty"`
	FirstHit      bool     `json:"firstHit"`
	SourceURL     string   `json:"sourceUrl,omitempty"`
	SourceBoard   string   `json:"sourceBoard,omitempty"`
	LimitGroups   bool     `json:"limitGroups,omitempty"`
	DirectWorkers int      `json:"directWorkers,omitempty"`
	MaxResults    int      `json:"maxResults,omitempty"`
}

// Result is an indexer candidate. Its reference and cache hashes are internal.
type Result struct {
	ID          string    `json:"id"`
	JobID       string    `json:"jobId"`
	Engines     []string  `json:"engines"`
	Subject     string    `json:"subject"`
	Poster      string    `json:"poster"`
	PostedAt    time.Time `json:"postedAt"`
	Size        int64     `json:"size"`
	Files       int       `json:"files"`
	Groups      []string  `json:"groups"`
	Complete    *float64  `json:"complete,omitempty"`
	NZBReady    bool      `json:"nzbReady"`
	CanonicalID string    `json:"canonicalId,omitempty"`
	Ref         string    `json:"-"`
	SHA256      string    `json:"-"`
	MsgsetHash  string    `json:"-"`
}

// ArchiveScanWorker summarizes the committed headers assigned to a search range.
type ArchiveScanWorker struct {
	First   int64 `json:"first,string"`
	Last    int64 `json:"last,string"`
	Scanned int64 `json:"scanned"`
	Total   int64 `json:"total"`
}

// ArchiveScanMatch identifies an article in the assembled Direct search result.
type ArchiveScanMatch struct {
	Position int64     `json:"position,string"`
	PostedAt time.Time `json:"postedAt"`
}

// ArchiveScanProgress describes the current group's workers and overall counts.
type ArchiveScanProgress struct {
	Group   string              `json:"group"`
	Workers []ArchiveScanWorker `json:"workers"`
	Scanned int64               `json:"-"`
	Total   int64               `json:"-"`
	Match   *ArchiveScanMatch   `json:"match,omitempty"`
}

// EngineState records the status of a single engine in a job.
type EngineState struct {
	Status     string `json:"status"`
	Count      int    `json:"count"`
	Error      string `json:"error,omitempty"`
	DurationMs int64  `json:"durationMs"`
}

// Job tracks the search and any one-shot send.
type Job struct {
	ID               string                 `json:"id"`
	Status           string                 `json:"status"`
	Query            Query                  `json:"query"`
	Engines          map[string]EngineState `json:"engines"`
	Results          []Result               `json:"results"`
	ResultsTruncated bool                   `json:"resultsTruncated,omitempty"`
	CreatedAt        time.Time              `json:"createdAt"`
	FinishedAt       *time.Time             `json:"finishedAt,omitempty"`
	Hit              *Hit                   `json:"hit,omitempty"`
	Send             *SendOutcome           `json:"send,omitempty"`
	Error            *Problem               `json:"error,omitempty"`
}

type ResultPage struct {
	Results    []Result `json:"results"`
	Total      int      `json:"total"`
	NextCursor string   `json:"nextCursor,omitempty"`
}

// Problem is safe to return to API clients.
type Problem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (p *Problem) Error() string { return p.Message }

// Hit identifies the selected result from a one-shot search.
type Hit struct {
	Engine   string `json:"engine"`
	ResultID string `json:"resultId"`
}

// SendOutcome records the state of a one-shot SABnzbd upload.
type SendOutcome struct {
	Status string      `json:"status"`
	Record *SendRecord `json:"record,omitempty"`
	Error  *Problem    `json:"error,omitempty"`
}

// SendRecord records a confirmed submission to SABnzbd.
type SendRecord struct {
	ID       string    `json:"id"`
	ResultID string    `json:"resultId"`
	NzoID    string    `json:"nzoId"`
	Category string    `json:"category"`
	Name     string    `json:"name"`
	User     string    `json:"user,omitempty"`
	Password string    `json:"-"`
	Priority int       `json:"priority"`
	Paused   bool      `json:"paused"`
	SentAt   time.Time `json:"sentAt"`
	Status   string    `json:"status"`
}

// HistoryItem pairs a persisted job with its confirmed sends.
type HistoryItem struct {
	Job   *Job         `json:"job"`
	Sends []SendRecord `json:"sends"`
}

// HistoryPage contains recent jobs and an optional cursor for older jobs.
type HistoryPage struct {
	Items      []HistoryItem `json:"items"`
	NextCursor string        `json:"nextCursor,omitempty"`
}
