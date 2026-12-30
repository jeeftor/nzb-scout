# Engines, search and NZB handling

## Engine interface
```go
type Engine interface {
  Name() string
  Validate(q Query) error                    // ErrSkipped if the query lacks what this engine needs
  Search(ctx context.Context, q Query, progress func(scanned, total int64)) ([]Result, error)
  FetchNZB(ctx context.Context, r Result) ([]byte, error)
}
```
- **Timeouts:** each engine has its own (config `engines[].timeout`).
- **HTTP clients:** HTTP engines share Go's default connection pool, decline redirects, and send `nzb-scout/<version>` as the User-Agent.
- **Health:** each engine keeps in memory its last success, last error and p50 latency over the last 50 calls.
- **Diagnostics:** a Settings test reports a safe failure reason, including a timeout, upstream HTTP status, or unrecognized response when available. Explicit engine tests, NNTP connection tests, and coverage checks log successes at Info and failures at Warn. Record elapsed time, the provider or engine, and overview method or check stage when available. Search and NZB failures log the engine, operation, elapsed time, reason, and job or result ID when applicable. Use debug logging to see successful background operations. Keep article headers, search terms, credentials, full URLs, and upstream response bodies out of diagnostics. A valid empty result is a success.

## Adapters
| Engine | Search | NZB | Notes |
|---|---|---|---|
| `easynews` | `GET https://members.easynews.com/2.0/search/solr-search/?fly=2&pby=1000&pno=1&sS=0&st=adv&safeO=0&sb=1&s1=dtime&s1d=-&s2=nsubject&s2d=%2B&s3=nrfile&s3d=%2B&gps=<header>` with Basic auth | multipart `POST /2.0/api/dl-nzb`: `autoNZB=1`, plus per item a key `<i>&sig=<sig>` with value `<id>\|b64(name):b64(ext)` | Keep only items that share the first non-empty set ID (`data[].19`). Fields: `0` id, `7` poster, `10` name, `11` ext, `ts` optional Unix posting seconds. A missing or invalid timestamp leaves the age unknown. Ported from nzb-monkey-go `easynews.go`. |
| `nzbindex` | `GET https://nzbindex.com/api/search?q=<header>` → `data.content[]` (`id, name, poster, posted, size, fileCount, complete, groups`) and `data.page` | `GET https://nzbindex.com/api/download/<id>.nzb` | JSON API. Explicit groups use repeated `groups` parameters. Follow zero-based `page` numbering through the reported pages. |
| `binsearch` | `GET https://binsearch.info/search?q=<header>`, HTML parsed with goquery | `GET https://binsearch.info/nzb?<id>=on` | Strict group filtering uses repeated `group` parameters. Follow zero-based `page` numbering while the pager has an enabled next control. |
| `nzbking` | Sign in lazily before use: `GET https://www.nzbking.com/signin.html`, extract the `csrfmiddlewaretoken` hidden input, then `POST /signin/` with form fields `csrfmiddlewaretoken`, `currenturl`, `user`, and `current-password`. Treat JSON sign-in status `0` or `1` as success. Search with `GET https://www.nzbking.com/?q=<header>` using the session cookie, HTML parsed with goquery | `GET https://www.nzbking.com/nzb:<id>/` with the same session | Disabled by default and requires account credentials. Reuse the session across requests. If a search or download returns the sign-in/paywall page, discard the session, sign in again, and retry the request once. |
| `directsearch` | Without a date, search the local header index. With a date, probe article ranges for `[date − hours_back, date + hours_forward]` (plus one day when only a date is given), then match overview subjects for each group in order | Built from matched overview records with nzbparser and stored in the content-addressed cache | Requires an indexed group or a post date. Uses explicit groups when supplied or configured groups otherwise. Uses the provider named in config. Reports indexed header scope for archive searches and position progress for live scans. |
| `prowlarr-<name>` | One engine per Usenet indexer synced from Prowlarr ([prowlarr.md](prowlarr.md)) | Through Prowlarr's download endpoint | Added at runtime. Skipped for strict group filtering. |

BinSearch may show an empty results table containing only its column headers. Treat that page as a successful search with no matches. Keep reporting an unrecognized page when the expected result structure is missing or candidate rows cannot be parsed.

NZBIndex and BinSearch paginate result sets. Request pages in order, preserving the search and group parameters, and append candidates in indexer order. The first request omits the page parameter; later requests use the indexer's zero-based `page` value. Stop at the reported final NZBIndex page, when BinSearch has no enabled next control, when enough rows are available to enforce the job's post-filter `maxResults` limit, or after 40 pages (at most 1,000 rows), whichever comes first. Treat malformed or unrecognized data on any requested page as an engine error rather than silently returning a partial set.

With strict group filtering, use explicitly requested groups or the configured Direct search defaults. Save the resolved groups with the job. Run NZBIndex, BinSearch, and eligible Direct search. Mark Easynews and NZBKing skipped because their group filters are unverified. Keep only candidates that report at least one selected group. Before export or SABnzbd handoff, require each file in the NZB to list at least one selected group. A crossposted file can list other groups as well.

Engines with missing credentials report `disabled`, and the UI says why (see ui.md). NZBKing credentials and session cookies never appear in URLs, diagnostics, logs, API responses, or job history. Sign-in requests go only to the fixed NZBKing HTTPS origin and decline redirects like other engine requests.

Direct search without a date reads the provider’s [local index](header-index-pilot.md#direct-search). Live Direct search first probes article ranges to locate the requested date window. It then reads overview metadata for that range in batches and matches subjects locally. It builds NZBs from the matching message IDs without fetching article bodies. The persistent NZB cache stores generated NZBs. A live scan reads overview records again for each dated request.

The boundary probe assumes article numbers are approximately chronological, then filters exact post dates during the scan. Each group has a budget of 256 boundary probes, each covering at most 64 article positions or the configured batch size, whichever is smaller. Exhausting that budget reports an error. During the scan, progress counts positions visited across the selected windows, including gaps in article numbers.

Overview metadata comes from one of three commands, tried in order until the server accepts one: `OVER`, `XHDR`, then `XOVER`. A command counts as unsupported when the server answers 500, 501, or 502; a 400 rejection moves to the next method and is reported when the connection does not survive it. The first method that returns an overview response is remembered for the provider and reused by later sessions. `XHDR` is probed before `XOVER` because some servers leave `XOVER` unanswered instead of rejecting it, while `XHDR` fails fast with explicit status codes. A provider that rejects every method fails overview scans with an unsupported error. `XHDR` returns one field per response, so the scan issues one `XHDR` request per field (subject, from, date, message-id, and bytes) for each bounded sub-range of at most 1024 article positions and merges the rows by article number. The method requires subject, date, and message-id; a rejected from or bytes field leaves that value unknown. Overview rows without usable dates or message IDs are skipped. Unavailable byte counts are treated as unknown. Invalid article numbering or truncated overview responses fail the scan.

Both direct search and completeness use the same context-aware NNTP transport with verified TLS when configured. The provider connection limit applies across searches, checks, and connection tests. A failed connection or unexpected protocol response is an error. For completeness, `223` counts as present and `430` counts as missing.

If a method accepts the one-article probe but rejects the requested range, try another method for the remainder of that range. Resume after the last returned row to avoid visiting it twice. A range-specific rejection does not permanently mark the provider as unsupported.

An explicit group coverage check uses the active configured provider and one shared connection slot. Read the estimated article count and bounds from GROUP. Sample up to 128 positions at each edge with the provider's detected overview method, merging overlapping ranges. Report the oldest dated header observed near the lower edge and the newest near the upper edge. If sampling is interrupted, keep the reported count and bounds and mark the sample incomplete. Log failures with the command stage and sanitized error. Coverage does not search by subject or download articles.

An explicit header size sample reads a recent range of up to 10,000 article positions from one configured group using one shared provider connection. Report the provider estimate, positions sampled, usable header count, byte size as uncompressed JSON Lines, elapsed time, and the overview method when known. The endpoint returns measurements only and creates no archive.

## NZBLNK
- Accept `nzblnk:?t=<title>&h=<header>&p=<password>&g=<group>&g=…&d=<DD.MM.YYYY | unix>` and the `nzblnk://?` form. The header is required and the title defaults to it. Repeated `g` values retain their order. Unknown params are ignored.
- `Format(Query)` round-trips with `Parse`. The UI uses it for "Copy as nzblnk".

## Orchestration
1. A job is created from `POST /api/v1/jobs` or from a query-string entry point.
2. Engines that fail `Validate` are marked `skipped`, with the reason.
3. Run eligible engines in the configured `first`, `next`, and `last` stages. Public indexers (`nzbindex`, `binsearch`, and `nzbking`) default to `first`, Easynews to `next`, and Direct search to `last`. Multiple engines may share a stage. Within a stage, start engines in config order with up to `search.concurrency` running at once. An engine subset uses the same stage order. Skip empty stages and keep strict group eligibility unchanged.
4. **With `FirstHit`:** advance only when a stage finishes without results. The first engine to return one or more results wins. Cancel any running peers in its stage and skip eligible engines that have not started. Both report `skipped` with the winning engine as the reason, but running peers retain their elapsed search time. Use a minimum of one millisecond for a running peer so the timeline can distinguish it from a never-started engine. Direct search requires at least one explicit or configured group with indexed headers, or a date for live search.
5. **Without `FirstHit`:** complete every eligible engine in each stage, then advance even when results were found.
6. Every state change publishes an event to the job's in-process bus (api.md §SSE). Late subscribers first get a `snapshot`.
7. With `maxResults`, retain at most that many candidate rows across the job in search completion order after strict group filtering. Engine result counts still report what the engine found before the job-level cap. Once the cap is reached, cancel running peers and skip engines that have not started. Set `resultsTruncated` when rows were discarded or remaining engine coverage was omitted; reaching the cap exactly as the search naturally completes is not truncation. In first-hit mode, coverage skipped because of the first hit does not count as cap truncation, though rows discarded by the cap still do. The cap is counted before exact duplicate merging; cached duplicates can therefore make the final canonical list smaller than the limit.
8. The job ends `done` if any engine succeeded, even with no results. It ends `failed` only if every engine errored.

For a one-shot send, a usable hit must fetch and normalize into a valid NZB. In first-hit mode try engines in completion order within the current stage, and try their candidates in the order returned. If all candidates fail, continue to the next eligible search stage. After an upload to SABnzbd is attempted, keep that result and report its outcome without trying additional uploads.

Job and availability-check state writes retry within a bounded budget. If a write still fails and the operation stops, report a terminal storage failure and preserve previously saved results. Saved availability reports keep provider rows that were already complete.

## NZB handling
- NZBs are fetched lazily, on the first check, download or send of a result.
- Normalization:
  - accept the HTTP and HTTPS Newzbin namespaces and unqualified NZBs, then write the canonical HTTP namespace;
  - decode UTF-8 and ISO-8859-1 source files, then write UTF-8;
  - set `<head><meta type="title">` when known;
  - set `<head><meta type="password">` from the search password when provided. Otherwise preserve any password in the source NZB;
  - drop duplicate segments;
  - sort files with par2 index files first, then by filename;
  - validate that it parses.
- The normalized NZB is stored by its sha256. `msgset_hash` is the sha256 of the sorted message-ID set.
- **Dedupe:** within a job, results with the same `msgset_hash` merge once their NZBs have been fetched. Keep the first cached result as canonical and list all of its source engines. Already-issued duplicate result IDs stay resolvable and retain their own NZB and metadata. Keep candidates separate until exact comparison is possible.

## Completeness check
- `STAT <message-id>` is sent to each provider in `check.providers`, over a pool with at most `providers[].connections` connections.
- **Sample (default):** every segment of every `.par2` index file, plus `max(sample_min, sample_pct%)` of the remaining segments, rounded up and spread evenly. **Full:** every segment. Both modes check each unique message ID once per provider.
- **Output:** a CheckReport with a percentage per successful provider. Progress is reported over SSE and the latest report is saved. A check times out after 30 minutes. A timed-out provider row reports its progress and error.
- **Thresholds,** used by the UI: ≥ 99.5% complete, ≥ 90% degraded, lower is incomplete.
