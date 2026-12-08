# Milestones

Build in order. Each milestone ends when its acceptance checks pass, and acceptance is recorded in the PR description.

| # | Scope | Acceptance |
|---|---|---|
| M1 | **Skeleton:** go module, the full config system and CLI (config.md), slog, store and migrations, `/healthz`, `/readyz`, `/version`, an embedded placeholder page, scratch Dockerfile, CI | `make test` is green; the image is under 25 MB and passes the read-only, random-UID run; `config print` redacts secrets and shows each value's source; an unknown key fails with its line number; build version matches in the CLI, API and placeholder footer |
| M2 | **NZBIndex + SABnzbd, end to end, API only:** jobs, results, NZB fetch and normalize, send, `/api/v1/search` one-shot with a pass-through authentication hook, and GHCR images for deployed acceptance | Pull the commit-specific image on the test host. A one-shot request with `header=<known>&send=1&paused=1&cat=test` and no API credentials lands a paused job in SAB with the right name, category and password |
| M3 | **Easynews engine + NZBLNK** | Fixture tests pass; a live Easynews search returns an NZB that SAB accepts; `POST /jobs {nzblnk}` works |
| M4 | **SSE, history, dedupe** | The event stream shows the engine lifecycle and which engines first-hit skipped. A later send still reaches an open stream. History survives a restart, interrupted jobs show as failed, and exact deduplication keeps existing result links usable. |
| M5 | **Web UI** (ui.md): search, sweep, results, send drawer, status pill, history, writable settings with config API, entry points `/search?…` and `/nzblnk` | Playwright + axe pass in both themes; screenshot review at `sm` and `lg`; a shared `/search?header=…` link runs on open; keyboard-only walkthrough works; Settings locks env overrides and saved edits take effect after restart |
| M6 | **BinSearch, NZBKing, direct search, completeness check** | Direct search finds a known post given a group and date, with live progress in the sweep; the check reports a percentage per provider; NZBKing is off by default and works when turned on (if the site is up) |
| M7 | **Release:** versioned image tags and attestations, GitHub release, `compose.example.yaml`, README usage docs, `v0.1.0` tag | `docker compose -f compose.example.yaml up` works from a clean checkout with only credentials supplied |
| M8 | **UI visual overhaul** (ui.md): refine layout, typography, color, components, and motion across Search, History, and Settings | Review before-and-after screenshots on phone and desktop in both themes. Keyboard, contrast, and search-to-send checks pass. |
| M9 | **Connection setup:** configure SABnzbd, Easynews, and NNTP from Settings, with optional SABnzbd server discovery | Fixtures cover privileged access, environment locks, write-only credentials, SABnzbd testing and discovery, and saving a discovered provider. |
| M10 | **Writable file mounts:** save Settings and connection setup to a configuration file bind-mounted directly into a Linux container | A fixture container saves a writable bind mount and the host file keeps the new value after restart. A read-only file bind stays locked. |
| M11 | **Engine diagnostics:** report safe failure details for Settings tests and search jobs | Test timeout, HTTP failure, malformed response, and redaction with fixtures. Confirm a valid empty response remains a successful search. |
| M12 | **Visible build version:** show the running version on every screen and in the first server startup log | Check Search, History, and Settings at phone and desktop widths. Verify the first log matches `/version` even at `warn` or `error`. |
| M13 | **User Script preview** (ui.md). Add an abook.link setup tab with the proposed handoff and a manual path to Search. | Open the tab directly and from navigation at phone and desktop widths. Verify the manual path and app version. |
| M14 | **Identifiable build label** (ui.md). Label stable versions and identify development builds by commit. | Check the app bar for a stable build and a commit-based build at 320px and desktop widths. |

Deploy commit-specific images from GHCR for live milestone acceptance. Keep environment-specific deployment files and credentials in that environment's repository.
