# HTTP surface

## Query-string entry points
These are first-class features: links built by hand, by bookmarklets or by scripts must keep working across versions.

Install the abook.link userscript at `GET /user-script/nzb-scout.user.js` from a build with the web UI. The app serves JavaScript with the configured public origin (`server.base_url`) or the request origin. The generated links use `/search?header=…&auto=1` with an optional title and NZB password, and include `source_url` for the originating discussion or post. When known, `source_board` identifies the assigned board. The script advertises its version and uses the same server endpoint for update checks and downloads. Increment the userscript version when its code changes.

| URL | Behaviour |
|---|---|
| `GET /search?header=…&title=…&password=…[&group=…&group=…&date=…&engines=a,b&limit_groups=1&max_results=…&source_url=…&source_board=…&auto=1&send=0&cat=…]` | Serves the UI with the form filled in. `auto` defaults to `1` when `header` is present, which starts a job straight away. `send=1` sends the first hit to SABnzbd automatically once the job finishes, and the UI shows that it did. Short aliases `h`, `t`, `p`, `g`, `d` are accepted. |
| `GET /nzblnk?link=nzblnk://…` (or raw `t,h,p,g,d` params) | Same as `/search`, filled in from an NZBLNK. Intended as the browser's `nzblnk` protocol handler (`navigator.registerProtocolHandler` requires the `web+` prefix, so the UI registers `web+nzblnk` and documents that limitation). |
| `GET /api/v1/search?header=…&title=…&password=…[&group&date&engines&first_hit=true&limit_groups=1&max_results=…&source_url=…&source_board=…&send=1&cat&priority&paused=1&check=0&wait=60]` | **Headless one-shot.** `header` is required. `title` defaults to the header and `password` is the optional archive password. Returns JSON and waits up to `wait` seconds (default 60, max 300). Omit `send` or set `send=0` to search only. Set `send=1` to hand the hit to SABnzbd. |

Example from a trusted LAN:

```sh
curl --get 'http://nzb.example.net:8080/api/v1/search' \
  --data-urlencode 'header=XYZ' \
  --data-urlencode 'password=ijk' \
  --data-urlencode 'title=Jef is awesome'
```

The equivalent URL is `/api/v1/search?header=XYZ&password=ijk&title=Jef%20is%20awesome`. The title needs no literal quotation marks. Add `--data-urlencode 'send=1'` to queue the hit. Responses from the query-string entry points use `Cache-Control: no-store`.

Set `direct_workers` on a search URL or `directWorkers` in a JSON job request to choose one to eight workers for a local Direct search. Omit the field to use four. Saving or repeating a job preserves explicit choices. Dated live scans use their existing provider connection limits.

Set `max_results` on a search URL or `maxResults` in a JSON job request to retain at most that many candidate results, from 1 to 10000. Omit the field for no additional cap. On `/nzblnk?link=…`, supply it as an outer nzb-scout parameter; it is not part of the NZBLNK format. The cap is counted before exact duplicate merging. When it discards rows or omits engine coverage, job responses report `resultsTruncated: true`. Saving or repeating a job preserves explicit choices.

Set `limit_groups=1` on a search URL or `limitGroups: true` in a JSON job request to require the selected newsgroups. Use the explicit groups when supplied and configured groups otherwise. A strict search with neither returns `400 invalid_query`. Disabling the option keeps existing engine behavior, including how NZBIndex uses explicit groups. The existing NZBLNK format still carries its group list independently.

Set `source_url` on a search URL or `sourceUrl` in a JSON query to save an abook.link permalink with the job. Supply `https://abook.link/d/<discussion-id>` or `https://abook.link/d/<discussion-id>/<post-number>` using positive decimal identifiers. Invalid URLs return `400 invalid_query`. This metadata is included in job and History responses. The server makes no request to the forum.

With that permalink, use `source_board` on a search URL or `sourceBoard` in a JSON query to save the originating forum board slug. Use up to 128 lower-case ASCII letters and digits with single hyphens between words. The userscript uses the current discussion's assigned board when it can identify one. If both a parent and child board are assigned, use the child. The API returns the field with the query. History constructs the forum link at `https://abook.link/t/<slug>`.

Set `check=1` to request a sample check on the selected result. This requires an enabled provider in `check.providers`. Its report is advisory, and a requested SABnzbd send can proceed before the check finishes. Read the latest report from the result's check URL if the one-shot wait expires first.

Omit the post date to search indexed headers with Direct search. Supply a post date for a bounded live NNTP scan.

The search uses configured engine stages. The default runs public indexers, then Easynews, then Direct search, and stops at the first hit. Direct search uses the configured groups when the request omits them. See [search orchestration](engines.md#orchestration).

The optional archive password can be supplied in a search request or when sending a result. The search password is saved with the job for resend and NZB export after a restart. Job and event responses omit the password. Send records persist the archive password used for that upload; only the history endpoint returns it on each send so History can display it — job, event, and send responses keep it hidden.

One-shot response fields:
```json
{ "job": { …Job }, "results": [ …Result ],
  "hit":  { "engine": "nzbindex", "resultId": "…" },
  "sent": { "nzoId": "SABnzbd_nzo_…" },
  "check": { …CheckReport } }
```
- `200`: found (and sent, if asked).
- `404`: the search finished with no usable result and no upstream error prevented completing the search.
- `202`: the job is still running. The `Location` header points to `/api/v1/jobs/{id}`. A timeout or client disconnect does not cancel the job. `wait=0` returns immediately when the job is still running.
- `409`: the job was cancelled while the one-shot caller was waiting.
- `502`: an upstream failure prevented the search, NZB fetch, or send from completing. The response includes the job and the error.
- `503`: no requested engine is available or the active-job limit is reached, or a job state update could not be saved. If the error reports an unknown send outcome, check the SABnzbd queue before submitting again.

For `send=1`, poll the original job URL after `202`. The job carries a `send` outcome with `pending`, `sending`, `sent`, `failed`, `unknown`, or `skipped` status. A successful outcome includes the send record with its SABnzbd ID. An unknown outcome means SABnzbd may already have accepted the upload. Check its queue before sending again. Each new one-shot GET creates a new job. An interrupted send is never retried automatically.

## REST `/api/v1`
Defined in `api/openapi.yaml`, which is authoritative. The UI's TypeScript types are generated from it.

| Method | Path | Body / params | Response |
|---|---|---|---|
| POST | `/jobs` | `Query`, or a standalone `{ "nzblnk": "…" }` (M3) | `201 Job` |
| GET | `/jobs/{id}` | | `Job` |
| GET | `/jobs/{id}/results` | `limit, cursor` | `{ results, total, nextCursor? }` |
| GET | `/jobs/{id}/sends` | | Confirmed `SendRecord[]` for this job, newest first. Returns an empty list for an existing job without sends. |
| POST | `/jobs/{id}/repeat` | | `201 Job`. Start a new search with the stored query, including archive metadata. Return a new job location. This action never repeats an upload. |
| DELETE | `/jobs/{id}` | | Request cancellation, `204`. Return `409` if the SABnzbd upload already started. |
| GET | `/jobs/{id}/events` | | SSE (below) |
| GET | `/results/{id}` | | `Result` |
| GET | `/results/{id}/nzb` | `include_password=1` (optional) | `application/x-nzb` attachment. Default filename `<name>.nzb`. With `include_password=1`, use `<name> {{<password>}}.nzb`. Return `409` if a password is missing or cannot be represented unchanged in a SABnzbd-compatible filename. |
| POST | `/results/{id}/check` | `{ full?, providers? }` | `202 { checkId }` |
| GET | `/results/{id}/check` | | `CheckReport` (latest) |
| POST | `/results/{id}/send` | `{ name?, password?, category?, priority?, paused? }` | `200 SendRecord` |
| POST | `/results/{id}/board-category` | `{ category }` | `204` after saving the selected live, visible category for the result’s saved abook.link board. Does not send the result. |
| GET | `/sab/categories` | | `string[]` |
| GET | `/sab/health` | | `{ status, message? }` with status `not_configured`, `available` or `unavailable`. Verifies access with the configured key. |
| GET | `/capabilities` | | `{ sabConfigured, checksAvailable, sabDefaultCategory?, sabVisibleCategories?, sabAbookCategoryMappings?, sabCanRememberBoard?, directArchiveGroups? }` from active configuration and the local index, without contacting external services. |
| GET | `/sab/status/{nzoId}` | | `{ status, percent, eta, sizeLeft }` |
| GET | `/history` | `limit, cursor, q` | `{ items: [{ job, sends }], nextCursor }` |
| DELETE | `/history` | | `204` after permanently deleting finished jobs. Return `409 history_busy` while search or result work is active. |
| GET | `/config` | | Redacted effective settings, sources, editability and any saved changes awaiting restart |
| PATCH | `/config` | [Partial config](config.md#settings-api) | Updated settings and restart status. `409` for a locked field or read-only config. `400` for an invalid edit. |
| POST | `/server/restart` | optional `{ confirm }` | `202` before shutdown begins; poll a health endpoint until the service returns. `409` with the active run's state while a header archive run is active unless `confirm` is true, which cancels the run first. In-flight searches are cancelled during shutdown. |
| GET, PATCH | `/setup` | `X-NZB-Scout-Setup-Key` and optional partial config on PATCH | Active settings, sources, locks and pending changes. PATCH supports connection destinations and write-only credentials. |
| POST | `/setup/sab/probe` | `X-NZB-Scout-Setup-Key` and `{ url }` | Verify that the selected address serves a SABnzbd version response without sending an API key. |
| POST | `/setup/sab/test` | `X-NZB-Scout-Setup-Key` and optional `{ url?, apiKey? }` | Verify category access using saved settings or permitted draft values. Require a freshly entered key for a different destination. |
| GET | `/setup/sab/servers` | `X-NZB-Scout-Setup-Key` | Discover SABnzbd NNTP server names, hosts, ports, TLS and connection counts using saved settings. |
| POST | `/setup/nzbget/probe` | `X-NZB-Scout-Setup-Key` and `{ url }` | Verify that the selected address answers like NZBGet without sending credentials. |
| POST | `/setup/nzbget/test` | `X-NZB-Scout-Setup-Key` and optional `{ url, username, password }` | Verify category access with saved or draft settings. A changed address never reuses saved credentials. |
| GET | `/engines` | | `[{ name, enabled, disabledReason, order, healthy, lastOk, lastError, p50Ms }]` |
| POST | `/engines/{name}/test` | | `{ ok, latencyMs, error?, code?, httpStatus? }`. Failures include a safe reason, with a status for an upstream HTTP failure. |
| GET | `/providers` | | `[{ name, host, connections, overview? }]` (secrets never included; `overview` is the detected method once known) |
| POST | `/providers/{name}/test` | optional `{ group }` | `{ ok, latencyMs, error?, overview?, overviewError? }`. With a group, also probes overview support and reports the detected method. |
| POST | `/providers/{name}/groups/coverage` | `{ group }` | Provider-estimated article count, first and last article positions as decimal strings when available, optional oldest and newest observed dates, and `sampleIncomplete: true` if date sampling failed after GROUP succeeded. |
| POST | `/providers/{name}/groups/sample` | `{ group, positions }` | Measure the newest 1–10,000 article positions. Return the group estimate, sampled positions, usable header count, uncompressed JSON Lines bytes, duration and optional overview method. |
| GET | `/openapi.json` | | the spec |

- **Errors:** `{ "error": { "code": "snake_case", "message": "Sentence explaining what happened and what to do." } }`. Codes include `invalid_query`, `not_found`, `engine_unavailable`, `sab_rejected` and `sab_unreachable`.
- **Archive failures:** failure ranges preserve numeric `first`/`last` for existing clients and provide exact decimal `firstPosition`/`lastPosition` for browser clients. When failed marks cannot be read, archive status includes `failedRangesError`.
- **Limits:** request bodies are capped at 1 MiB.
- **Download client:** `sab`-named routes, fields and error codes describe the active client ([nzbget.md](nzbget.md#shared-behavior)).
- **SABnzbd setup:** changing a saved address with an existing key requires an explicit replacement or empty key in the same PATCH.
- **NZB export:** use the saved search password first, then the source NZB password. All NZB download responses use `Cache-Control: no-store`. The password-bearing filename is generated on request.
- **Completeness:** `POST` defaults to the configured providers, with optional `providers` and `full` overrides. `GET` returns `404` until a check has been requested and then reports `id`, `resultId`, `full`, `status`, and `providers`. Each provider row reports `provider`, `checked`, `present`, `total`, `done`, and either `percent` on successful completion or an `error` on failure. A repeated request while a check is running returns the active check ID if its options match, or `409` otherwise.
- **Milestone scope:** M2 adds the NZBIndex and SABnzbd API. M3 adds Easynews fallback and accepts NZBLNK in `POST /jobs`. Combining a link with query fields returns `400`. M4 adds events and history. M5 adds the UI and Settings API. Provider connection tests and completeness checks start in M6.
- **Job results:** job responses include `resultsTruncated` when a requested result limit stopped the search early. Return canonical results in stored result order (`position`, then result ID), excluding exact duplicate aliases. Use a default limit of 100 and a maximum of 500. Pass the returned opaque `nextCursor` unchanged to fetch the next page. `total` is the canonical result count in the same database snapshot and can change while the job is running or exact duplicates are merged. A cursor is valid only for its own job; an unknown, malformed, or cross-job cursor returns `400 invalid_query`. `GET /jobs/{id}` continues to embed the complete canonical result list for compatibility.
- **History:** return newest jobs first, including their confirmed sends. Match `q` against header or title, with a default limit of 50 and a maximum of 200. Pass the returned `nextCursor` unchanged to fetch the next page.
- Clearing history applies across all filters. It removes finished jobs and their saved results, checks and send records. Removed job links return `404`. The app cleans up cached NZBs with no remaining references. SABnzbd downloads stay in SABnzbd.
- **M2 search inputs:** use `first_hit=true` or `false` to override the configured default. Dates accept `YYYY-MM-DD`, RFC 3339, `DD.MM.YYYY`, or numeric Unix seconds. A `HEAD` request to the one-shot endpoint returns `405`.

## Health endpoints

- `GET /healthz` returns `200` with `ok` when the HTTP server is running. It makes no outbound calls.
- `GET /readyz` checks SQLite on demand. It returns `200` when the database is ready or `503` with reasons. Use `GET /api/v1/sab/health` for SABnzbd health. See [handoff](sabnzbd.md).

## Version endpoint

- `GET /version` returns `200` JSON with `version`, `commit`, and `buildDate`, using the build metadata printed by `nzb-scout version`. Unversioned development builds use `dev`. An uninjected commit or date uses `unknown`. The endpoint requires no credentials, makes no outbound calls, and sends `Cache-Control: no-store`.

## SSE: `GET /api/v1/jobs/{id}/events`
```
event: snapshot  data: Job
event: engine    data: { engine, status, count?, error?, durationMs? }
event: progress  data: { engine, scanned, total }
event: result    data: Result
event: results   data: { results: []Result }
event: check     data: { checkId, resultId, provider, checked, present, total, done, percent?, error? }
event: sent      data: SendRecord
event: done      data: { status }
```
- For a live Direct search, `progress` counts visited article positions. For archive Direct search, `total` is the committed indexed header count in scope, and `scanned` counts headers in completed batches. An optional `archive` object contains the current `group` and `workers`, each with decimal string `first` and `last` article positions and numeric `scanned` and `total` header counts. The last progress update for a successful archive search can include `archive.match` with the matched article `position` as a decimal string and the assembled result's `postedAt` timestamp. The latest progress for an active engine follows the snapshot for late or reconnecting clients.
- A keepalive comment is sent every 15 s.
- The stream stays open after `done`, so later check and send events still arrive. The client closes it.
- `results` replaces the result list after exact deduplication. On reconnect, the client gets a fresh snapshot. A slow client can reconnect if it falls behind the event buffer.

## Auth
- **Initial LAN API:** `/api/v1/*` requires no credentials. Limit access to a trusted LAN or put the app behind an authenticating reverse proxy. The archive `password` query parameter is used to unpack the post.
- **Authentication hook:** register `/api/v1/*` behind one pass-through middleware hook. In the initial build it forwards requests unchanged. Optional API key configuration, validation, and credential prompts are deferred.
- **Recording the user:** the first header found from `server.trusted_user_headers` is recorded as `user` on sends. These headers grant no access. A proxy used for attribution must strip client-supplied copies and set its own authenticated identity.
- **CORS and mutation requests:** there is no CORS. For API mutations, including `GET /api/v1/search` with `send=1` or `check=1`, any supplied `Origin` must match the app's origin and any supplied `Sec-Fetch-Site` must be `same-origin`. A mismatch returns `403` before the operation starts. Scripts may omit both headers. Use `server.base_url` to set the app's origin behind a proxy.
- **MCP endpoint:** `POST /mcp` serves the read-only MCP tools in [mcp.md](mcp.md). It sits outside `/api/v1` but inherits the same trust model: trusted LAN or an authenticating reverse proxy, with no credentials of its own until the deferred API-key work lands. Browser cross-origin POSTs are rejected like API mutations; non-browser MCP clients send no `Origin` header.
- **Browser-page auto-send:** `/search` and `/nzblnk` require `Sec-Fetch-Site: same-origin` on the original navigation to honor `send=1`. Otherwise the page can search and must ask the user before sending.
