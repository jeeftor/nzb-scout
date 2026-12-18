# Architecture

## Components
```
Browser (Svelte SPA) ──HTTP/SSE──┐
Scripts / bookmarklets ──HTTP────┤
                                 ▼
                    nzb-scout (Go, :8080)
     ┌──────────┬───────────┬───────────┬──────────┐
     api/       search/     check/      sab/       store/ (SQLite)
                  │            │          │
           engines/*        NNTP pool   SABnzbd /api
  easynews nzbindex binsearch nzbking directsearch
     │        │        │        │         │
  Easynews  NZBIndex BinSearch NZBKing  NNTP providers
```
- **Runtime:** Go 1.26 or newer, with the standard `net/http` router.
- **UI:** Vite + Svelte 5 + TypeScript, built to `web/dist` and embedded with `go:embed`. The UI uses the same HTTP API as scripts, with SSE for live updates. There is no Node at runtime.
- **Libraries:**
  - `github.com/Tensai75/subjectparser` — yEnc subject parsing for direct search
  - `github.com/Tensai75/nzbparser` — NZB parse/write
  - `github.com/PuerkitoBio/goquery` — HTML scrapers
  - `modernc.org/sqlite` — pure-Go SQLite, so the build needs no cgo
  - Cobra, Viper and YAML v3 — CLI and configuration
- **Licensing:** the project is MIT. The search adapters and SABnzbd handoff are ported from nzb-monkey-go. Its copyright and MIT license are preserved in `NOTICE` and included with distributions containing the ported code.

## Repository layout
```
nzb-scout/
├─ README.md  NOTICE  LICENSE
├─ spec/                        # this specification
├─ Makefile                     # dev, test, lint, build, docker, smoke
├─ Dockerfile                   # node → go → scratch (container.md)
├─ compose.yaml                 # search and export deployment
├─ compose.setup.yaml           # opt in to browser connection setup
├─ compose.example.yaml         # environment-managed SABnzbd example
├─ .github/workflows/
│   ├─ ci.yml                   # Go, web, image and container checks
│   ├─ integration.yml          # fixture NNTP and SABnzbd download
│   └─ release.yml              # multi-arch image → ghcr.io/<owner>/nzb-scout
├─ go.mod
├─ main.go                      # root entry point for `go run main.go`
├─ cmd/nzb-scout/main.go        # → internal/cli
├─ internal/
│   ├─ cli/                     # serve | healthcheck | config … | version
│   ├─ config/                  # embedded config.example.yaml, config loading, validation and redaction
│   ├─ domain/                  # Query, Result, Job, CheckReport, SendRecord
│   ├─ nzblnk/                  # parse/format nzblnk://
│   ├─ engines/                 # Engine interface, registry, one file per engine, testdata/
│   ├─ search/                  # search and completeness jobs, fan-out, event bus
│   ├─ nzb/                     # normalize, merge, meta injection, hashing
│   ├─ nntp/                    # bounded provider connections and NNTP commands
│   ├─ sab/                     # SABnzbd client
│   ├─ store/                   # SQLite schema, migrations, queries
│   └─ api/                     # handlers, SSE, entry points, SPA serving
├─ api/openapi.yaml             # source of truth for /api/v1
└─ web/
    ├─ src/
    │   ├─ main.ts  App.svelte
    │   ├─ lib/       api.ts (HTTP helper) schema.ts (generated OpenAPI types)
    │   ├─ styles/    tokens.css base.css
    │   ├─ fonts/     self-hosted woff2 (ui.md §Typography)
    │   ├─ routes/    Search History Settings Job
    │   └─ components/ (ui.md §Components)
    └─ dist/                    # gitignored, embedded at build
```

## Domain model
```go
type Query struct {
  Header   string     // required
  Title    string     // display + SAB job name; default = Header
  Password string     // optional archive password, saved with the job; omitted from job responses
  Groups   []string   // optional; Direct search uses configured defaults when omitted
  Date     string     // optional; selects live NNTP for Direct search
  Engines  []string   // optional subset; defaults to all enabled engines
  FirstHit bool       // stop the staged search after the first non-empty result
  DirectWorkers int   // optional worker count for local Direct search
}

type Result struct {
  ID       string     // ULID
  JobID    string
  Engines  []string   // engines that returned this same file set (deduped)
  Subject  string
  Poster   string
  PostedAt time.Time
  Size     int64
  Files    int
  Groups   []string
  Complete *float64   // indexer-reported completeness, if any
  NZBReady bool
  CanonicalID string // set on a result that merged into another result in the same job
  ref      engineRef  // engine-private (ids, sigs); never serialized to clients
}

type EngineState struct {
  Status     string // queued|searching|found|none|error|skipped|disabled
  Count      int
  Error      string
  DurationMs int64
}

type Job struct {
  ID         string
  Status     string // running|done|failed|cancelled
  Query      Query
  Engines    map[string]EngineState
  Results    []Result
  CreatedAt  time.Time
  FinishedAt *time.Time
}

type CheckReport struct {
  ID, ResultID string
  Full         bool
  Status       string // running|done|failed
  Providers    []ProviderCheck
}

type SendRecord struct {
  ID, ResultID, NzoID, Category, Name, User string
  Password string // archive password used for this send; only history exposes it
  Priority int
  Paused   bool
  SentAt   time.Time
  Status   string // queued|downloading|paused|completed|failed|unknown
}
```

## Persistence
- **Database:** SQLite at `<data_dir>/nzb-scout.db` in WAL mode.
- **Tables:**
  - `jobs(id, query_json, status, engines_json, created_at, finished_at, outcome_json)`
  - `results(id, job_id, engines_json, subject, poster, posted_at, size, files, groups_json, ref_json, nzb_sha256, msgset_hash, complete, position, canonical_id, cache_sequence)`
  - `check_reports(result_id, id, report_json)` stores the latest check per result. The unused `checks` table from the initial schema is preserved for existing databases.
  - `sends(id, result_id, nzo_id, category, priority, paused, name, user, sent_at, last_status, password)`
- **Migrations:** embedded, and versioned with `PRAGMA user_version`.
- **Archive passwords:** save the search password in `query_json` for resend and export. Job, event, and ordinary send payloads omit it, including the job embedded in history. Persist the resolved password used for each upload in `sends.password`; only the send entries returned by the history endpoint expose that field.
- **NZB cache:** `<data_dir>/nzb/<sha256>.nzb`. Cached NZBs may contain archive password metadata. Startup prunes expired finished jobs and deletes their cached files when no remaining result references them.
- **Running jobs:** the in-memory state is authoritative while a job runs. It's written through to SQLite on each state change, so a restart marks interrupted jobs as `failed` with the error "interrupted by restart".
- **Running checks:** save the latest report before streaming a progress event. A restart marks interrupted checks as `failed` and keeps completed provider rows.
- **One-shot sends:** persist the chosen result and `sending` state before uploading. Commit confirmed send records and the terminal job outcome together. A restart marks an interrupted `sending` outcome `unknown` and keeps the job available for polling.
