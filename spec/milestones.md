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
| M15 | **Clear history** (api.md, ui.md). Permanently remove finished jobs after confirmation. | Verify cancellation, deletion across filters, kept SABnzbd downloads, and a retryable conflict while work is active. |
| M16 | **Search URL examples** (ui.md). Show how to start or prefill a search from a URL. | Expand the examples on a phone and verify the header, optional fields, and review mode against the existing URL entry point. |
| M17 | **Installable abook.link userscript** (ui.md, api.md). Configure the script from the running nzb-scout instance and open a prefilled Search form from an unlocked release. | Verify the installer destination, locked and unlocked states, optional passwords, author and title, and navigation between discussions with local fixtures. |
| M18 | **Visible NZB passwords** (ui.md). Show archive passwords in Search and the SABnzbd send drawer. | Verify the typed or prefilled archive password is visible, can be edited, and still reaches the send action. |
| M19 | **Radar logo animation** (ui.md). Rotate the radar sweep on hover or keyboard focus. | Verify one rotation with motion enabled and a still logo with reduced motion. |
| M20 | **Userscript release metadata** (ui.md, api.md). Prefer the post's title and author, show the radar icon, and advertise updates from the same server. | Verify post metadata takes precedence, incomplete metadata falls back, and the installer supplies the logo and versioned update information. |
| M21 | **Public release hardening** (security.md, release.md). Use a supported, patched Go toolchain, update affected runtime dependencies, and ship runtime license notices. | Gate publication on vulnerability scans of both Linux image binaries. Verify runtime notices are present and the quick start keeps the service on loopback. |
| M22 | **Start searches from abook.link** (ui.md, api.md). Put the userscript action under the release's search string and start the search on click. | Verify the button layout and a single search request carrying the header, title and optional password. |
| M23 | **Highlight the abook.link search action** (ui.md). Place the amber search button next to the Unlocked badge. | Verify light and dark themes, wrapping on narrow screens, placement on posts without a status row, and search on click. |
| M24 | **Search-first setup and optional services** (ui.md, api.md, container.md). Start Compose with public search and export, show which optional actions are available, and guide administrators through testing and saving a SABnzbd connection. | Verify fresh Compose and existing SABnzbd deployments, readiness during a SABnzbd outage, search and export without credentials, draft connection tests and redaction, and the result actions with and without providers. |
| M25 | **Grouped Settings and Direct search defaults** (engines.md, config.md, ui.md). Organize Settings by task, let users find settings by name, and expose the ordered Direct search group defaults. | Verify section navigation and filtering, saved and environment overrides, default and explicit groups, date requirements, and engine-specific fields on desktop and mobile. |
| M26 | **Direct search group coverage** (api.md, engines.md, ui.md). Edit the ordered group list and probe coverage using a configured NNTP provider. | Verify list edits and unsaved group probes, bounded sampling, empty and sparse groups, provider errors, and mobile and keyboard operation. |
| M27 | **NNTP overview compatibility** (api.md, engines.md, ui.md). Detect an overview method and use it for Direct search and group coverage. | Verify the provider diagnostic, command and field fallback, bounded XHDR batches, and uninterrupted article ordering with fixture servers. Exercise coverage and Direct search on the deployed provider for live acceptance. |
| M28 | **Header sampling** (api.md, engines.md, ui.md). Measure a bounded recent header sample from a Direct search group in Settings. | Verify sparse-group counts, serialized size, selected-provider routing, and rendered estimates without an archive write. |
| M31 | **Header archive pilot** (header-archive-pilot.md). Write one bounded recent scan to reusable compressed overview batches. | Verify the mount marker, bounded ranges, duplicate avoidance after retries and tail growth, and UI progress and cancellation. Measure a live run before sizing a full archive. |
| M32 | **Headers archive visibility** (header-archive-pilot.md, ui.md). Show saved months, elapsed time, automatic totals refresh, and background archive activity. | Verify existing chunks supply dates without NNTP requests, run status stays accurate, and the UI works in both themes and at phone width. |
| M33 | **Direct search settings** (ui.md). Expose the configured provider list and archive directory, and move the live scan date window to Advanced tuning. | Verify saved and unset providers, deployment-managed storage, image-neutral defaults, and per-search group overrides on desktop and mobile. |
| M34 | **Local SQLite header index** (header-index-pilot.md). Import saved NAS batches and preview matches without a date. | Verify two matches, transactional retries, corrupt or changed files, empty index, SQLite metrics, and browser import and lookup. |

| M35 | **Continue older header archiving** (header-archive-pilot.md). Extend the saved archive by a bounded range toward the provider’s retention limit and organize storage by group and provider. | Verify continuation after cancellation and restart, reuse across gaps, empty and exhausted groups, archive controls, and SQLite import after a same-filesystem archive move. |

| M36 | **Archive all retained headers** (header-archive-pilot.md). Confirm and archive the provider’s full retained range at start. | Verify ranges larger than one million, cancellation and rerun without duplicate downloads, moving provider bounds, and the confirmation and progress UI. |
| M37 | **Scheduled header catch-up** (header-archive-pilot.md). Offer an opt-in cadence for saving new positions after a group’s archive. | Verify the cadence, disabled defaults, sequential use of the archive writer, missing baselines, cancellation, retention gaps and continuation without duplicates. |

| M38 | **History engine outcome badges** (ui.md). Show every engine that found results, with red for search failures. | Verify multi-engine hits, deduplicated results, legacy hits, other outcomes, contrast in both themes, and wrapping at phone width. |

| M39 | **Search group picker** (ui.md). Choose from configured Direct search groups in the Search form. | Verify zero, one, and multiple configured groups, priority order, the minimum selection, and preserved group overrides from links and History. |

| M40 | **Strict indexer group filtering** (api.md, engines.md, ui.md). Opt in to group-limited NZBIndex and BinSearch queries. | Verify repeated group parameters, explicit skips, omitted or configured groups, strict result and NZB validation, and UI/History preservation. |

| M41 | **Automatic SQLite header import** (header-index-pilot.md). Opt in to background indexing of completed archive batches. | Verify restart recovery, imports during an active archive, batch deduplication, bounded retry and manual recovery, missing mounts, safe failures and cancellation. |

| M42 | **Retention timeline on Headers** (header-archive-pilot.md). Show saved positions and gaps within provider retention, and load diagnostics on arrival. | Verify retained coverage, sparse ranges, optional monthly counts, automatic reads, and phone-width layout. |

| M43 | **Engine sources in Search** (ui.md). Show engine badges under each result and bundle available timeline favicons. | Verify per-result badges, merged sources, local icons, and both themes at phone width. |

| M44 | **Download category visibility** (sabnzbd.md, ui.md). Move SABnzbd defaults to Downloads and let the operator choose which categories the Send drawer offers. | Verify live choices, empty settings, wildcard/default behavior, stale categories, link overrides, temporary connection failures, and saved settings. |

| M45 | **Compact local header index** (header-index-pilot.md). Store equivalent data in a narrower SQLite schema and explicitly rebuild an existing index from its archive. | Verify identical literal lookup and article metadata, legacy ledger reconciliation, safe publication, interrupted or failed rebuilds, queued automatic imports, and compare index size on a scratch sample. |

| M46 | **Simpler search and retention display** (ui.md, header-archive-pilot.md). Keep dates out of the standard Search form and display the retention timeline newest first. | Verify undated form behavior, dated link and History compatibility, group controls, and unchanged coverage totals. |

| M47 | **Original post links in History** (ui.md, api.md). Save the abook.link post or discussion that launched a search. | Verify reply and shared-release URLs, URL validation, persistence, search again, and existing entries without an originating link. |

| M48 | **Live archive coverage** (header-archive-pilot.md). Refresh saved coverage during archive runs and clarify the run-size control. | Verify the oldest edge fills before backfill stops, counts stay exact, and the run-size selector is available between runs. |

| M49 | **Local header archive schedules** (header-archive-pilot.md, config.md). Schedule nightly or weekly catch-up at a selected time and show the current time in that zone. | Verify existing schedules, local calendar and daylight saving behavior, and saved Settings controls. |

| M50 | **abook.link board categories** (ui.md, api.md, sabnzbd.md). Carry the source forum to History and let operators prefill the Send drawer by exact board slug. | Verify assigned board selection, navigation between discussions, configured category prefill, explicit overrides, and unavailable categories. |

| M51 | **Archive-backed Direct search** (header-index-pilot.md, engines.md, ui.md). Find complete or partial posts in imported headers from Search without a date. | Verify the legacy and compact indexes, actual NZB segments, group overrides, readiness, limits, cancellation, and dated live searches. |

| M52 | **Forum links on Search** (ui.md). Show the original abook.link post and board with a search. | Verify both form and result views, older links with only a post, and hidden links for untrusted URL values. |

| M53 | **Default automatic header imports** (header-index-pilot.md, config.md). Index saved batches automatically for configured archives and simplify Settings. | Verify default import, explicit opt-out compatibility, and a clean startup without an archive. |

| M54 | **Archive throughput and ETA** (header-archive-pilot.md). Show newly saved headers per minute and estimated time remaining. | Verify estimates ignore saved batches, tolerate sparse ranges, and disappear when a run stops or has no work left. |

| M55 | **Persistent Settings actions** (ui.md). Keep save, discard, and save feedback in view while Settings scrolls. | Verify the actions remain reachable at phone width when adding a download mapping and after navigating between settings sections. |

| M56 | **Remember board categories from Send** (ui.md, api.md, sabnzbd.md). Show the board and save an explicit category choice for it. | Verify known and missing boards, live category eligibility, immediate mapping changes, locked settings, and independent send failure behavior. |

| M57 | **First-visit Search guide** (onboarding.md, ui.md). Introduce public search, show enabled engines, and link to optional connections. | Verify dismissal and reopening, keyboard focus, browsing without storage, links that bypass the guide, and searching without setup. |

| M58 | **Direct Getting started link** (onboarding.md). Open the Search guide from a shareable URL. | Verify the path in the production UI, reopening after dismissal, and compatibility with the previous link. |

| M59 | **Simpler Headers workspace** (header-archive-pilot.md, ui.md). Put archive actions, progress, and coverage first. Group occasional diagnostics together. | Verify archive actions and status are visible at phone and desktop widths, archive protections hold, and samples, index maintenance, and monthly counts remain available. |

| M60 | **Synthetic integration screenshots** (integration.md). Exercise the first-visit setup and real SABnzbd with local NNTP fixtures. | Verify connection discovery, archived Direct search, downloaded bytes, and uploaded screenshot artifacts independently of publication. |

| M61 | **Retention calendar ticks** (header-archive-pilot.md). Show the observed year span alongside the article coverage bar. | Verify newest-first annual ticks, tight layouts, missing endpoint dates, and unchanged article counts. |

| M62 | **Direct search progress** (ui.md, header-index-pilot.md). Show how many indexed headers are in scope for an archive search and a distinct live scan percentage. | Verify archive and live indicators, late subscribers, reduced motion, and terminal results. |

| M63 | **Saved header calendar** (header-archive-pilot.md). Align year labels with the actual posting months. | Verify the calendar matches monthly counts even when article positions and dates diverge. |

| M64 | **Read-only abook.link catalogue prototype** (abook-catalogue.md). Add a tab for optional forum catalogue search. | Verify scope, filters, pagination, error states, credential handling, and the forum handoff. |

| M65 | **abook.link connection setup** (abook-catalogue.md). Save the write-only developer key and explain the forum session requirement. | Verify authenticated saves, deployment locks, restart status, and the sign-in reminder. |

| M66 | **abook.link forum account test and board picker** (abook-catalogue.md). Test the two connections separately and load visible boards. | Verify fixture login, secret handling, scope display, board selection, and manual fallback. |

| M67 | **Archive fetch retries** (header-archive-pilot.md). Retry transient NNTP failures during archive runs with backoff and a bounded budget, then report the exhausted error on Headers. | Verify a flaky provider recovers mid-run, a dead provider fails after the budget with saved ranges intact, and fatal errors still stop immediately. |

| M68 | **Signed-out discussion recovery** (ui.md). Detect the forum's not-found page for signed-out visitors and offer a sign-in path that returns to the discussion. | Verify the prompt appears only when signed out, the return link survives login, and member views are untouched. |

| M69 | **Remove forum account board test** (abook-catalogue.md). Drop the forum credential test, board picker, and its setup endpoint; keep the manual board slug filter. | Verify catalogue search still filters by a typed slug and no forum credential path remains. |

| M70 | **Userscript install indicator** (ui.md). Let the userscript report its version on the nzb-scout User Script page. | Verify the page shows not-detected by default, installed with the served version after injection, and the metadata version stays in sync. |

| M71 | **Archive index and failure memory** (header-archive-pilot.md). Track saved/failed ranges in a local SQLite index, skip failed ranges on later runs, and treat dial timeouts as transient. | Verify coverage loads from the index, a dead range is recorded once and skipped, clearing failed marks restores retries, and a flaky dial recovers within the retry budget. |

| M72 | **Headers workspace redesign** (ui.md). Rework the Headers tab into per-group status cards with inline actions, promoted failed-range warnings, and a compact storage summary. | Verify each group's actions, progress with a throughput graph, coverage bar with failed-range marks, a dense saved/failed/missing coverage grid with per-cell detail, monthly counts, and Archive tools remain reachable without regressing the Settings variant of the shared group list. |
| M73 | **abook.link shareable search URLs** (abook-catalogue.md). Read catalogue filters from URL params on load and support auto-search. | Verify /abook?title=...&auto=1 runs a search, submitted searches update the URL, and invalid or missing params degrade to the empty form. |
| M74 | **Active-range highlight on coverage grid** (ui.md, header-archive-pilot.md). Report the in-flight article range in run status and highlight it on the Headers coverage grid. | Verify the grid marks the chunk being fetched during a run, updates as chunks complete, and clears when the run ends; status JSON exposes the range. |
| M75 | **Adaptive archive fetch concurrency** (header-archive-pilot.md, ui.md). Run batches through N concurrent NNTP sessions with a per-run speed selector and an Auto mode that ramps until provider pushback. | Verify fixed and Auto modes scale throughput, transient failures reduce concurrency without failing the run, failed ranges still mark once, and the grid highlights all in-flight ranges. |
| M76 | **MCP server, read-only tools** (mcp.md). Serve streamable-HTTP MCP at /mcp with header_search, abook_search, archive_status, and job_status tools. | Verify an MCP client lists and calls all four tools, results match the web UI data, mutations are absent, and auth follows the existing LAN/proxy trust model. |
| M77 | **Live fetch-speed adjustment** (header-archive-pilot.md, ui.md). Change worker count or Auto mode on a running archive without restarting it. | Verify speed changes apply mid-run, shrinking drains gracefully, the selector reflects the effective mode, and idle runs reject the change. |
| M78 | **Bar-style archive throughput graph** (ui.md). Draw one bar per status poll so stalls read as gaps and bursts as teeth. | Verify bars render per poll interval, zero-rate intervals leave visible gaps, and axes and the current/peak caption still read correctly. |
| M79 | **Archive run observability** (header-archive-pilot.md, ui.md). Report per-chunk attempt and last-error state in `activeRanges`, a bounded recent-events feed and a lifecycle `phase` in run status, structured logs for retries and batch completions, and a live activity feed plus phase label on Headers. | Verify a retrying chunk reports its attempt and error, the phase names each run stage, the event feed stays bounded, completed and failed batches log exactly once, and the UI feed updates during a run. |
| M80 | **Parallel CI jobs** (release.md). Split the serial CI job into four concurrent jobs — Go checks, web UI checks, amd64 image plus smoke tests, and arm64 image export — that together still run the full suite on every pull request. | Verify all existing checks still run on PRs, the workflow conclusion still gates merges and release evidence reuse, the tested-tree artifact and screenshots still upload, and wall-clock time drops meaningfully. |
| M81 | **Per-worker live state** (header-archive-pilot.md, ui.md). Report each fetch worker's stage — waiting for a batch, acquiring a session, fetching headers, in retry backoff, writing the batch file, or retiring — with its chunk, attempt, last error, stage elapsed time, and retry countdown in run status, and render a per-worker status strip on Headers. | Verify each worker's stage transitions appear in status during a run, retry backoff shows a countdown, idle and retiring workers are distinguishable, and the UI strip updates live. |
| M82 | **Deferred chunk retries** (header-archive-pilot.md). On a transient chunk failure, park the batch in a deferred queue with its retry state instead of blocking the worker, keep fetching later batches, and revisit deferred batches after the main queue drains or their backoff elapses. A batch that exhausts its cumulative retry budget is marked failed and the run continues; session-level failures that prevent opening NNTP sessions still abort the run. | Verify a flaky batch defers and later succeeds without stalling other workers, a dead batch is marked failed while the run continues past it, a provider outage still aborts the run, and failed marks behave as before across runs. |
| M83 | **Fast-path releases** (release.md). Carry the CHANGELOG entry in the release milestone's pull request so the tagged tree matches the CI-tested tree, and have CI image jobs push a staging tag that the publish job promotes instead of rebuilding. | Verify a tag on a tested tree skips the check job, the publish job promotes the staged image for both architectures with attestation and release notes, mismatched trees still run the full suite, and staged tags never become versioned aliases. |

| M84 | **Adaptive batch subdivision** (header-archive-pilot.md). When a batch exhausts its NNTP retry budget, split it into halves that re-enter the fetch queue instead of marking the whole chunk failed; recurse on repeated exhaustion down to single-article batches so dead articles mark failed precisely while neighboring live positions still save. | Verify a batch with scattered dead articles salvages the live positions, dead ranges mark at fine granularity, subdivision stays bounded per run, and provider-outage aborts still work. |

| M85 | **Restart from the UI** (config.md, ui.md). Add a server restart action so settings that require a restart can be applied without SSH; the process exits cleanly and the container restart policy brings it back. | Verify the endpoint refuses or confirms during an active archive run, the UI shows pending-restart state and a restart action, the service comes back with saved settings active, and deployments without a restart policy are documented as unsupported. |

| M86 | **Archive retry and UI review fixes** (header-archive-pilot.md, ui.md). Retry recorded failures from Headers, make restart discoverable, collapse the detailed coverage grid, and serve the embedded favicon. | Verify targeted retry and retained failure marks on cancellation, restart search and shortcut, phone grid navigation, and the SVG response from the embedded server. |

| M87 | **Browser-specific userscript warning** (ui.md). Put a browser-specific setup warning above the install button and show a green confirmation when the script reports its version. | Verify Firefox and Safari warning states, successful detection, and keyboard access to the walkthrough. |

| M88 | **Release readiness fixes** (ui.md, abook-catalogue.md, release.md). Recover the Headers badge after a temporary status failure, enable all supported catalogue filters on their own, and document compatibility and recovery. | Verify a first-request failure followed by successful archive polling. Verify filter-only catalogue searches and links. |

| M89 | **First stable release** (release.md, testing.md). Publish 1.0 after the deployed candidate passes the upgrade rehearsal and the synthetic integration check. | Verify existing history and archive state, undated Direct search, archive reuse after restart, and a paused SABnzbd test send. Record optional rollback as untested when skipped. |

| M90 | **Theme color roles** (ui.md). Give light mode neutral surfaces and use shared colors for actions, warnings, activity, success, and errors in both themes. | Verify the Safari warning, primary actions, search outcomes, and archive progress in both themes at desktop and phone widths. |

| M91 | **Userscript install flow** (ui.md). Keep the browser warning concise and give installation one primary action. Make reinstall secondary when the userscript is detected. | Verify the missing, Safari, and installed states, along with the install and reinstall link destination. |

| M92 | **UI review fixes** (ui.md, abook-catalogue.md). Preserve Settings drafts, clarify restart and activity, improve narrow layouts, and distinguish applied catalogue filters. | Verify navigation, settings recovery, live History, archive completion with failures, and catalogue pagination. |

| M93 | **UI follow-up fixes** (ui.md). Preserve saved search metadata on replay, refresh connection and archive status, and keep narrow and short-screen actions usable. | Verify replay with an archive password, restart status and draft protection, background archive completion, setup links, mobile availability, and action-level failure feedback. |

| M94 | **abook.link browser sign-in status** (abook-catalogue.md). Show the latest forum session observation beside catalogue search. | Verify signed-in, signed-out, unknown, stale, and missing-script states, and preserve catalogue filters while checking. |

| M95 | **Guided connection setup.** Show each optional connection task and direct users to the relevant setup controls (onboarding.md). | Verify task permissions, pending restart state, direct links, and the Search shortcut. |

| M96 | **Archive and SQLite stats.** Show archive coverage and SQLite index progress together (header-index-pilot.md). | Verify saved positions and indexed headers stay distinct and pending counts and speed refresh during a run. |

| M97 | **Configurable engine priority.** Assign engines to search stages in Settings (engines.md, config.md). | Verify defaults for old configurations, stage scheduling, selected engines, and Stop at first hit. |

| M98 | **Release-readiness fixes.** Preserve search timing after first-hit cancellation, keep onboarding recovery clear, and stop showing stale archive speeds. | Verify concurrent stages, settings retry, unavailable archive storage, and synthetic upgrade and rollback. |

| M103 | **Production readiness.** Recover failed local job writes, preserve the archive range ledger through compact publication, and require exact-tree integration evidence for releases. Improve archive and SABnzbd status in the UI and document setup and upgrade. | Verify SQLite faults and archive migration, exact job sends, History expiry, archive coverage at large article numbers, and the CI proof and fallback paths. Ship a pre-1.0 build for deployed acceptance. |

| M104 | **Direct search feedback.** Give local searches time to finish, allow cancellation, and explain how to refine a search that hits the match budget. | Verify local cancellation, live-scan timeout, and the status and refinement messages in Search. |

| M105 | **Parallel Direct search.** Scan disjoint SQLite ranges with up to four workers and show completed batch progress. | Verify cumulative progress, cancellation, one shared budget, and multipart matches across worker boundaries. |

| M106 | **Direct search progress and worker tuning.** Shorten the header totals, mark the matched article, and select the number of workers for each search. | Verify compact counts, exact totals, the result marker, default and explicit worker counts, and replay. |

| M107 | **Steady Direct search progress.** Keep live header counts and elapsed seconds aligned as values change. | Verify trailing zeroes, tabular digits, stable count and percent widths, and exact counts on hover. |

| M108 | **Search progress, posting dates, and userscript detection.** Share the Headers progress ring, show saved result dates in History, and use the page-wide userscript report in the installation panel. | Verify both progress rings, one or several History dates, and the userscript warning, installation, and update states. |

| M109 | **Documentation screenshots from CI.** Expand the UI and synthetic download captures and document where to find them. | Verify the new PNGs in both GitHub Actions artifacts. |

| M110 | **Illustrated first search and download.** Use selected CI captures for the README and user guide. | Verify the referenced captures show the documented actions, and publish the documentation patch release. |

| M114 | **Send & Close for userscript jobs.** When a job carries an abook.link source permalink, the send drawer offers **Send & Close** between **Send to SABnzbd** and **Download NZB**; the userscript opens search tabs with `window.open` so they stay script-closable. | Verify the button appears only for source-linked jobs, the send completes, the tab closes when the browser allows it, and a refused close leaves the normal sent state. |

| M115 | **Embedded modal search on abook.link.** Each release keeps the amber **Search in nzb-scout** button opening a full tab and gains a compact secondary button that opens the search in a modal overlaying the forum. The app serves an embeddable layout with `embed=1`, frames are limited to the abook.link origin, and a postMessage bridge closes the modal after **Send & Close** or the modal's own close control. Failed embedding falls back to the tab. | Verify both buttons, modal load, close on control and Send & Close, expand-to-tab, tab fallback with framing blocked, and unchanged behavior with no modal support. |

| M117 | **Userscript scan efficiency and modal polish.** The forum scanner ignores mutations inside its own injected UI and text mutations outside release gates, extracts post metadata without layout-forcing reads, closes the modal with `Esc`, and the modal's expand control carries the embedded app's current location instead of restarting the search. | Verify text mutations outside gates trigger no scan, gate edits still re-render actions, `Esc` dismisses the modal, and expand-to-tab after a completed search lands on the same job. |

| M118 | **Stable-release errata.** Correct archive-password spec accounting, document the archive filesystem hard-link requirement, measure image payload deterministically for both architectures, make production-scale header previews usable, and add maintenance and security-reporting automation. | Verify the specs agree with history send-password behavior, payload measurement matches exported image contents and passes both architectures, the archive requirement is documented, preview lookup returns common matches from the production-scale index, and the automation configuration is valid. |

| M119 | **Paginated job results** (api.md, ui.md). Add cursor pagination for canonical results within a job and render large Search result lists in batches without changing global sort or filter semantics. | Verify page bounds, cursor validation and ordering, duplicate exclusion, compatibility of embedded job results, batched rendering, keyboard actions, filters, sorts, and live updates. |

| M120 | **Search result limits and numbered pages** (api.md, engines.md, ui.md). Add an optional per-search maximum result count with explicit truncation metadata, and replace incremental row batching with numbered Search pagination while preserving global sort and filter semantics. | Verify input validation, URL round trips, engine stopping and skipped states, truncation persistence and notices, duplicate interaction, page bounds and sizes, keyboard actions, filters, sorts, live updates, and backward compatibility when no limit is set. |

| M121 | **NZBKing account sign-in** (engines.md, config.md, security.md, ui.md, onboarding.md). Configure write-only NZBKing credentials, sign in through the site's CSRF form, reuse and recover the session cookie, and expose the connection in setup while keeping the engine disabled by default. | Verify fixture coverage for the login form contract, successful sign-in, rejected credentials, session reuse, one reauthentication after expiry, search and NZB fetch request shapes, redaction, deployment locks, missing-credential disablement, and setup editing. Verify a live credentialed search and NZB fetch on the deployed test host. |

| M122 | **NZBGet download client** (nzbget.md, config.md, api.md, ui.md). Select NZBGet as the download client, configure and test it with write-only credentials, choose a category, send results, and follow queue and completion status. SABnzbd stays the default. | Verify request shapes, rejection and unknown outcomes, redaction, priority and paused sends, status mapping, unchanged SABnzbd behavior, and a real NZBGet download of the synthetic fixture with matching bytes. |

Deploy versioned images from GHCR for live milestone acceptance. Keep environment-specific deployment files and credentials in that environment's repository.
