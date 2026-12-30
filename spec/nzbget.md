# NZBGet handoff

NZBGet is the alternative download client. `download_client: nzbget` selects it. SABnzbd stays the default, so existing deployments keep their behavior. One client is active at a time, and changing it takes effect after restart.

All calls are JSON-RPC `POST {nzbget.url}/jsonrpc` with positional parameters ([API reference](https://nzbget.com/documentation/api/)). Credentials travel only in the HTTP Basic `Authorization` header. They never appear in URLs, logs, API responses or job history. Redirects are declined.

| Purpose | Method |
|---|---|
| Address check | `version` without credentials. A `401` with the `NZBGet` realm confirms the service. |
| Health and categories | `config`, keeping only the `CategoryN.Name` values in number order, cached for 5 minutes for sends |
| Send | `append` with filename `<name>.nzb`, base64 content, category, priority, `addPaused`, duplicate mode `SCORE`, and the archive password as the `*Unpack:Password` post-processing parameter |
| Status | `listgroups`; if the job isn't in the queue, `history`. `status` supplies the download rate for an ETA. |

- **Account:** use the control or restricted user. The add-only user cannot read categories or status, so the connection test rejects it.
- **Send success:** a positive NZBID, stored as the job ID. `0`, an RPC error or an HTTP 4xx is a rejection. A lost response, an upstream 5xx or an unreadable response leaves acceptance unknown. Never retry an uncertain upload automatically.
- **Priority:** nzb-scout keeps one priority scale for both clients. `-100` and `0` send `0`; `-1` sends `-50`; `1` sends `50`; `2` sends `900` (force); `-2` or `paused: true` adds the job paused.
- **Status mapping:**
  - queue `QUEUED` → `queued`; `PAUSED` → `paused`; downloading and post-processing states → `downloading`
  - history `SUCCESS/*` and `WARNING/SCRIPT` → `completed`; `FAILURE/*`, `DELETED/*` and other warnings → `failed`
  - an ID from another client, or one NZBGet no longer lists → `unknown`
- **Duplicates:** NZBGet's duplicate check still applies. A job it removes as a duplicate shows `failed`.

## Shared behavior

The API keeps its 1.x names for both clients: the `/api/v1/sab/*` routes, the `sab`-prefixed capability fields, `nzoId`, and the `sab_*` error codes all describe the active client. `capabilities.downloadClient` names it. Categories, the visible list, board mappings and priority defaults come from the active client's own section (`sabnzbd` or `nzbget`). Server discovery stays SABnzbd-only.
