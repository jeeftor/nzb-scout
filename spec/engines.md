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

## Adapters
| Engine | Search | NZB | Notes |
|---|---|---|---|
| `easynews` | `GET https://members.easynews.com/2.0/search/solr-search/?fly=2&pby=1000&pno=1&sS=0&st=adv&safeO=0&sb=1&s1=dtime&s1d=-&s2=nsubject&s2d=%2B&s3=nrfile&s3d=%2B&gps=<header>` with Basic auth | multipart `POST /2.0/api/dl-nzb`: `autoNZB=1`, plus per item a key `<i>&sig=<sig>` with value `<id>\|b64(name):b64(ext)` | Keep only items that share the first non-empty set ID (`data[].19`). Fields: `0` id, `7` poster, `10` name, `11` ext. Ported from nzb-monkey-go `easynews.go`. |
| `nzbindex` | `GET https://nzbindex.com/api/search?q=<header>` → `data.content[]` (`id, name, poster, posted, size, fileCount, complete, groups`) | `GET https://nzbindex.com/api/download/<id>.nzb` | JSON API. |
| `binsearch` | `GET https://binsearch.info/search?q=<header>`, HTML parsed with goquery | `GET https://binsearch.info/nzb?<id>=on` | All CSS selectors live in one table at the top of the file, covered by a fixture test. |
| `nzbking` | HTML scrape (port) | port | Disabled by default. |
| `directsearch` | `nntpDirectSearch`: BoundariesScanner over `[date − hours_back, date + hours_forward]` (plus one day when only a date is given), then MessageScanner(header), for each group in order | Built from the matched overview records with nzbparser | Requires Groups and Date. Uses the provider named in config. Reports progress. |

Engines with missing credentials report `disabled`, and the UI says why (see ui.md).

Direct NNTP search first probes article ranges to locate the requested date window. It then streams overview metadata for that range in batches and matches subjects locally. It builds NZBs from the matching message IDs without fetching article bodies. The persistent NZB cache stores generated NZBs. Direct search keeps no persistent cache of overview records, so a new scan fetches those records again.

## NZBLNK
- Accept `nzblnk:?t=<title>&h=<header>&p=<password>&g=<group>&g=…&d=<DD.MM.YYYY | unix>` and the `nzblnk://?` form. The header is required and the title defaults to it. Repeated `g` values retain their order. Unknown params are ignored.
- `Format(Query)` round-trips with `Parse`. The UI uses it for "Copy as nzblnk".

## Orchestration
1. A job is created from `POST /api/v1/jobs` or from a query-string entry point.
2. Engines that fail `Validate` are marked `skipped`, with the reason.
3. Run eligible engines in three stages: public indexers (`nzbindex`, `binsearch`, and `nzbking` when enabled), Easynews, then direct NNTP. Within a stage, start engines in config order with up to `search.concurrency` running at once. An engine subset uses the same stage order. Skip empty stages.
4. **With `FirstHit`:** advance only when a stage finishes without results. The first engine to return one or more results wins. Cancel any remaining work in its stage and mark later eligible engines `skipped` with the reason that the winning engine found a result. Direct NNTP only runs if the request has a group and post date.
5. **Without `FirstHit`:** complete every eligible engine in each stage, then advance even when results were found.
6. Every state change publishes an event to the job's in-process bus (api.md §SSE). Late subscribers first get a `snapshot`.
7. The job ends `done` if any engine succeeded, even with no results. It ends `failed` only if every engine errored.

For a one-shot send, a usable hit must fetch and normalize into a valid NZB. Try candidates in engine result order. If all candidates fail, continue to the next eligible search stage. After an upload to SABnzbd is attempted, keep that result and report its outcome without trying additional uploads. M3 tries NZBIndex first and Easynews next when enabled and configured.

## NZB handling
- NZBs are fetched lazily, on the first check, download or send of a result.
- Normalization:
  - set `<head><meta type="title">` when known;
  - set `<head><meta type="password">` from the search password when provided. Otherwise preserve any password in the source NZB;
  - drop duplicate segments;
  - sort files with par2 index files first, then by filename;
  - validate that it parses.
- The normalized NZB is stored by its sha256. `msgset_hash` is the sha256 of the sorted message-ID set.
- **Dedupe:** within a job, results with the same `msgset_hash` merge once their NZBs have been fetched. Keep the first cached result as canonical and list all of its source engines. Already-issued duplicate result IDs stay resolvable and retain their own NZB and metadata. Keep candidates separate until exact comparison is possible.

## Completeness check
- `STAT <message-id>` is sent to each provider in `check.providers`, over a pool with at most `providers[].connections` connections.
- **Sample (default):** every segment of every `.par2` index file, plus `max(sample_min, sample_pct%)` of the remaining segments, spread evenly. **Full:** every segment.
- **Output:** a CheckReport with a percentage per provider. Progress is reported over SSE.
- **Thresholds,** used by the UI: ≥ 99.5% complete, ≥ 90% degraded, lower is incomplete.
