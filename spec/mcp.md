# MCP server

Expose nzb-scout to MCP clients (chat assistants, automation) through a streamable-HTTP endpoint embedded in the same Go service. The first release is read-only: it answers questions about the archive and catalogue without starting jobs or sending downloads.

## Endpoint and transport

Serve MCP at `POST /mcp` (and `GET /mcp` for server-sent events if the SDK requires it) using the official Go MCP SDK's streamable HTTP transport. Stateless request handling is acceptable; no session affinity beyond what the transport needs. The endpoint lives beside `/api/v1` and inherits the same trust model: trusted LAN or an authenticating reverse proxy. If the deferred API-key work lands, MCP callers must present the same credential.

## Tools (first release, read-only)

- `header_search` — search saved archived headers by subject text via the existing header index. Parameters mirror the index search: provider, group, needle, bounded result count.
- `abook_search` — query the abook.link catalogue with the same filters as the web tab (title, author, narrator, series, board) and return discussion links plus release metadata. Requires the configured developer key; report unconfigured state clearly.
- `archive_status` — report archive run state, coverage summary, and failed ranges for a provider/group from the range index.
- `job_status` — report the state of a search job by ID (queued/running/complete, result count, engine outcomes) without mutating it.

Tools return compact structured results. Errors surface as tool errors with actionable messages (missing key, group not configured, provider unreachable). No tool may start a search, archive run, or SABnzbd send in this release.

## Explicitly out of scope for now

- `send_to_sabnzbd` and any mutation tool — downloads are real-world side effects and wait for the API-key/auth decision.
- A separate MCP proxy process — embedded keeps one deployable.
- Per-client credentials or scopes.

## Acceptance

An MCP client can connect to `/mcp`, list the four tools, and complete `header_search`, `abook_search`, `archive_status`, and `job_status` calls against a configured deployment. Responses match the data the web UI shows for the same queries. CI covers tool registration, request handling, and error mapping with fakes; live-provider acceptance runs on a deployed host.
