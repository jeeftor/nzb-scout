# HTTP surface

## Query-string entry points
These are first-class features: links built by hand, by bookmarklets or by scripts must keep working across versions.

| URL | Behaviour |
|---|---|
| `GET /search?header=…&title=…&password=…[&group=…&group=…&date=…&engines=a,b&auto=1&send=0&cat=…]` | Serves the UI with the form filled in. `auto` defaults to `1` when `header` is present, which starts a job straight away. `send=1` sends the first hit to SABnzbd automatically once the job finishes, and the UI shows that it did. Short aliases `h`, `t`, `p`, `g`, `d` are accepted. |
| `GET /nzblnk?link=nzblnk://…` (or raw `t,h,p,g,d` params) | Same as `/search`, filled in from an NZBLNK. Intended as the browser's `nzblnk` protocol handler (`navigator.registerProtocolHandler` requires the `web+` prefix, so the UI registers `web+nzblnk` and documents that limitation). |
| `GET /api/v1/search?header=…&title=…&password=…[&group&date&engines&send=1&cat&priority&paused=1&check=0&wait=60]` | **Headless one-shot.** Waits up to `wait` seconds (max 300). See below. |

One-shot response:
```json
{ "job": { …Job }, "results": [ …Result ],
  "hit":  { "engine": "nzbindex", "resultId": "…" },
  "sent": { "nzoId": "SABnzbd_nzo_…" },
  "check": { …CheckReport } }
```
- `200`: found (and sent, if asked).
- `404`: the job finished with no results.
- `202`: still running when `wait` ran out. Poll `/api/v1/jobs/{id}`.
- `502`: found, but the send to SABnzbd failed. The body includes the error.

## REST `/api/v1`
Defined in `api/openapi.yaml`, which is authoritative. The UI's TypeScript types are generated from it.

| Method | Path | Body / params | Response |
|---|---|---|---|
| POST | `/jobs` | `Query`, or `{ "nzblnk": "…" }` | `201 Job` |
| GET | `/jobs/{id}` | | `Job` |
| DELETE | `/jobs/{id}` | | cancel, `204` |
| GET | `/jobs/{id}/events` | | SSE (below) |
| GET | `/results/{id}` | | `Result` |
| GET | `/results/{id}/nzb` | | `application/x-nzb`, `Content-Disposition: attachment; filename="<name>.nzb"` |
| POST | `/results/{id}/check` | `{ full?, providers? }` | `202 { checkId }` |
| GET | `/results/{id}/check` | | `CheckReport` (latest) |
| POST | `/results/{id}/send` | `{ name?, password?, category?, priority?, paused? }` | `200 SendRecord` |
| GET | `/sab/categories` | | `string[]` |
| GET | `/sab/status/{nzoId}` | | `{ status, percent, eta, sizeLeft }` |
| GET | `/history` | `limit, cursor, q` | `{ items: [{ job, sends }], nextCursor }` |
| GET | `/engines` | | `[{ name, enabled, disabledReason, order, healthy, lastOk, lastError, p50Ms }]` |
| POST | `/engines/{name}/test` | | `{ ok, latencyMs, error? }` |
| GET | `/providers` | | `[{ name, host, connections }]` (secrets never included) |
| POST | `/providers/{name}/test` | | `{ ok, latencyMs, error? }` |
| GET | `/healthz` | | `200 ok`. Liveness only; makes no outbound calls. |
| GET | `/readyz` | | `200` once the store is OK and SAB has answered `version`, otherwise `503` with the reasons |
| GET | `/openapi.json` | | the spec |

- **Errors:** `{ "error": { "code": "snake_case", "message": "Sentence explaining what happened and what to do." } }`. Codes include `invalid_query`, `not_found`, `engine_unavailable`, `sab_rejected` and `sab_unreachable`.
- **Limits:** request bodies are capped at 1 MiB.

## SSE: `GET /api/v1/jobs/{id}/events`
```
event: snapshot  data: Job
event: engine    data: { engine, status, count?, error?, durationMs? }
event: progress  data: { engine, scanned, total }
event: result    data: Result
event: check     data: { resultId, provider, checked, present, total, done }
event: sent      data: SendRecord
event: done      data: { status }
```
- A keepalive comment is sent every 15 s.
- The stream stays open after `done`, so later check and send events still arrive. The client closes it.

## Auth
- The app has no login. It expects a reverse proxy with forward-auth (Authentik, Authelia, oauth2-proxy and similar) in front of it.
- **Recording the user:** the first header found from `server.trusted_user_headers` is recorded as `user` on sends.
- **API key:** if `server.api_key` is set, any `/api/v1/*` request without a trusted user header must present `X-Api-Key: <key>` or `?apikey=<key>`, otherwise it gets `401`. This covers scripts that bypass the proxy on a LAN.
- **Trust boundary:** the app assumes the trusted headers can only come from the proxy. That's why the docs require that the app's port not be reachable except through the proxy, or that an `api_key` be set.
- **CORS:** none. State-changing endpoints reject requests whose `Origin` doesn't match `server.base_url` (when that is set).
