# Decision log

These are short records of choices that shape the design. Add new entries at the bottom; don't rewrite old ones. Supersede them instead.

| # | Date | Decision | Why |
|---|---|---|---|
| 1 | 2026-12-07 | Native Go service rather than wrapping the nzb-monkey-go CLI | Typed API, concurrent engines, live progress over SSE, one static binary. nzb-monkey-go (MIT) libraries and engine logic are reused rather than shelled out to. |
| 2 | 2026-12-07 | v1 engines: Easynews API, NZBIndex, BinSearch, direct NNTP search, plus NZBKing off by default | NZBKing is down; the others are up, and direct search works without any indexer. |
| 3 | 2026-12-07 | Spec first, in `spec/`, before code | Scope is agreed and reviewable before building, and the spec stays the source of truth. |
| 4 | 2026-12-07 | Deploy as a `scratch` image: read-only, non-root, config at `/config`, state at `/data` | Small attack surface and a simple runtime contract. That's why all tooling is subcommands of the binary. |
| 5 | 2026-12-07 | Config: YAML + `NZBSCOUT_*` env + `_FILE` secrets, strict validation, no hot reload | Works for committed config files, env-only compose and Docker secrets alike. Strictness catches typos early. |
| 6 | 2026-12-07 | No built-in login; rely on proxy forward-auth with an optional API key | Avoids duplicating identity. The API key covers scripts that bypass the proxy. |
| 7 | 2026-12-07 | Svelte 5 SPA embedded in the binary | A rich live UI with no Node at runtime. |
| 8 | 2026-12-07 | This repo is public and environment-agnostic; deployment specifics live in the deploying environment's own repo | Keeps private infrastructure details out of the public repo. |
| 9 | 2026-12-07 | Port nzb-monkey-go's SABnzbd and engine code rather than importing it | That code is in `package main`, depends on global config and args, and can't be imported. The reusable pieces (`nntpDirectSearch`, `nzbparser`, `nntp`) are separate modules and are imported as-is. |
| 10 | 2026-12-07 | Trusted-LAN API without credentials by default, with optional header authentication (supersedes #6) | Simple search URLs work on the LAN. When a key is configured, every API caller must supply it. A proxy can authenticate browsers and supply the key upstream. |
| 11 | 2026-12-07 | Defer API key support and use a pass-through authentication hook in the initial API (supersedes #10) | The first build serves a trusted LAN. A shared hook leaves room for optional authentication in a later change. |
| 12 | 2026-12-07 | Create YAML on first start and allow Settings to edit file-backed values | Environment and flags retain precedence. Settings shows the source and locks overrides. Saved changes take effect on restart. |
| 13 | 2026-12-07 | Search public indexers first, then Easynews, then direct NNTP | Search the header through public indexers before using account-backed search or scanning groups. Public indexers can still run concurrently. |
| 14 | 2026-12-07 | Save optional archive passwords with jobs and support explicit SABnzbd-style filename export | Resend and export work after restart. SABnzbd API keys and provider credentials remain secret. |
| 15 | 2026-12-07 | One-shot jobs continue after the HTTP wait, and polling reports the send outcome | A slow response does not require a second upload. Preserve unknown outcomes without automatic retry. Select the first candidate with a usable NZB before attempting a send. |
| 16 | 2026-12-07 | Accept the `nzblnk:?` and `nzblnk://?` link forms | Both forms map to the same job input. Keep the header required and use it as the title fallback. |
| 17 | 2026-12-07 | Deduplicate fetched NZBs by message-ID set within each job and retain duplicate IDs | Exact comparison avoids hiding lookalike posts and preserves prior result and send references. |
| 18 | 2026-12-07 | Use a shared, context-aware NNTP transport for direct search, checks, and provider tests (supersedes the NNTP library choice in #9) | Bound concurrent use of each provider, enforce cancellation on reads as well as writes, and verify TLS. Reuse the upstream search approach and NZB encoding. |
| 19 | 2026-12-07 | Use named volumes in the default Compose deployment and publish stable images from tags on commits reachable from `master` | First start can write configuration and state with the default non-root UID. Stable tags follow milestone acceptance and retain an exact version for reproducible pulls. |
| 20 | 2026-12-07 | Allow connection setup with an optional dedicated setup key | A trusted administrator can save connection details in the browser. Existing LAN search retains its current access model. SABnzbd discovery can supply server details while provider passwords are entered separately. |
| 21 | 2026-12-07 | Support in-place saves for writable single-file mounts on Linux | A mount point cannot be atomically replaced. Keep atomic replacement for directory mounts and regular files. |
| 22 | 2026-12-07 | Preview the abook.link userscript flow before offering an installable script | The user thanks the post. A future script can read the visible search string and optional metadata, using the existing Search entry point. |
| 23 | 2026-12-07 | Clear history permanently deletes finished jobs after confirmation | Clearing applies across filters and keeps SABnzbd downloads. Wait for search and result work to finish so a send or cache write can complete safely. |
| 24 | 2026-12-07 | Serve a configured userscript from the User Script tab | The user unlocks a release through the forum. A link uses the existing Search entry point for review with the destination preconfigured by the app. |
| 25 | 2026-12-07 | Put browser search URL examples next to the Search form | Users can see supported fields and how to prefill a search using the existing URL entry point. |
| 26 | 2026-12-07 | Use visible inputs for NZB archive passwords | Users can check the unpacking password before searching or sending to SABnzbd. Connection and setup credentials continue to use secret fields. |
| 27 | 2026-12-07 | Prefer labeled metadata from the release post and use the install endpoint for userscript updates | A release can use a different title or author from the discussion heading. The userscript manager can check the same nzb-scout server for new versions. |
| 28 | 2026-12-07 | Scan both release architectures and include runtime license texts in the image | Build-time checks cover the distributed binaries and license materials accompany the distribution. The patched HTML parser dependency requires Go 1.26 or later. |
| 29 | 2026-12-07 | Place the abook.link search action beside the Unlocked badge | The primary action appears as soon as the release is unlocked. Keep the action near the search field on posts without a status row. |
| 30 | 2026-12-07 | Start with search and export, then connect optional services | Monitoring treats SABnzbd outages separately from app readiness. Administrators choose an address and can confirm the service and its API key before saving. |
| 31 | 2026-12-07 | Configure the default Direct search groups per deployment | A dated search uses the configured group list when the request omits groups. Explicit groups keep portable links and individual searches precise. |
| 32 | 2026-12-07 | Organize Settings around Connections, Search & engines, Advanced, and Shortcuts | Users see one task at a time. A search field finds configuration settings across sections while keeping unsaved edits. |
| 33 | 2026-12-07 | Give Direct search its own Settings section and label the group and date controls in Search | Users can find the default groups and scan settings in one place and override them for a dated search. |
| 34 | 2026-12-07 | Use expandable help next to Settings labels | Users can read about a setting with a mouse, touch, or keyboard. The extra text stays collapsed until needed. |
| 35 | 2026-12-07 | Put frequently used Direct search settings before advanced tuning | Users can update groups, provider, and date offsets without scrolling through connection limits and implementation details. The settings finder searches both. |
| 36 | 2026-12-07 | Prioritize the search title and result actions on the results page | Users can recognize the search, check availability, and download the NZB while engine diagnostics remain available on demand. |
| 37 | 2026-12-07 | Check newsgroup coverage on demand using bounded NNTP samples | Users can estimate the age and size of a group before starting a search or saving the group list. |
| 38 | 2026-12-07 | Use distinct accent colors and an expandable setup guide | Violet navigation, blue engine activity, amber hits, green success and coral errors make states easier to scan. Deployment instructions are visible on request. |
| 39 | 2026-12-07 | Give Search, History and User Script a consistent visual hierarchy | The primary action is easy to locate on each page. Supporting details stay near the fields and actions they explain. |
