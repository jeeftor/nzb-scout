# Changelog

## 1.3.0

- Add authenticated NZBKing search and NZB downloads. NZBKing now signs in through the site's CSRF form, reuses its in-memory session, and signs in again once if the session expires. Configure the write-only `nzbking.username` and `nzbking.password` settings through Connection setup, YAML, `NZBSCOUT_NZBKING_USERNAME`, `NZBSCOUT_NZBKING_PASSWORD`, or their `_FILE` variants, then enable the `nzbking` engine. The engine remains disabled by default.
- Connection setup and Getting started now include NZBKing alongside Easynews, with credential redaction, deployment locks, and restart-aware setup status.

Userscript 1.0.18.

## 1.2.0

- Add an optional **Max results** search cap (1–10,000 candidates) across the Search form, browser URLs, JSON jobs, and one-shot searches. Reaching the cap cancels or skips remaining engine coverage, preserves the cap on repeat searches, and records `resultsTruncated` on the job; Search explains when additional matches may be missing. NZBIndex and BinSearch stop pagination once they have enough rows to enforce the cap, and exact duplicate merging still happens later.
- Replace incremental **Show more** batching with numbered result pages. Search shows 50 rows per page by default, offers 25, 50, and 100 rows per page, keeps global engine filtering and sorting semantics, resets appropriately, and clamps the page when live result updates shrink the list.

Userscript 1.0.18.

## 1.1.0

- Add `GET /api/v1/jobs/{id}/results` with cursor-based pagination for canonical results within a search job. API clients can read up to 500 results per page and use the returned cursor for the next page; existing job responses still embed the complete result list.
- Large Search result lists now render 50 rows at a time with a **Show more** action, reducing browser work for broad searches. Engine filters and sorting still apply across the complete result list before rows are shown.

Userscript 1.0.18.

## 1.0.1

- Follow NZBIndex and BinSearch result pagination. Exact headers split across indexer pages now return the complete available set — up to 1,000 rows — instead of stopping after the first 25 collections.

Userscript 1.0.18.

## 1.0.0

First stable release. Starting with 1.0, documented configuration keys, environment variables, and secret-file conventions stay compatible across 1.x, as do the `/api/v1` contracts, browser search and NZBLNK links, and the userscript installation URL. Persisted upgrades read or migrate saved configuration, job history, and the header archive without asking operators to discard them.

- The upgrade from 0.29.0 or later keeps your existing configuration, History, and header archive. Back up all three before upgrading. This release requires no manual migration or header index rebuild. See the [upgrade guide](docs/user-guide.md#upgrade-and-verify).
- The documentation now covers the embedded modal search on abook.link: the compact radar button beside **Search in nzb-scout**, dismissing with `Esc` or **× Close**, expanding the modal into a full tab that continues the same job, and the tab fallback when embedding fails. The send drawer's **Send & Close** action for forum-launched searches is documented alongside the modal's automatic close.
- The troubleshooting guide explains the modal's embed fallback — a reverse proxy adding its own restrictive `Content-Security-Policy` or `X-Frame-Options` header — and the walkthrough screenshots reflect the current buttons.
- The header archive setup documentation states that the archive filesystem must support hard links. SQLite header-index previews now scan backward from the newest archived positions so common lookups can return from a production-scale index instead of sorting it first. A security reporting policy is included, and release automation checks a deterministic uncompressed image payload size for both Linux architectures.

Userscript 1.0.18.

## 0.35.0

- The abook.link userscript no longer reparses every release on every page mutation. Scans now skip the script's own injected UI, timestamp-style text churn outside release areas, and attribute noise elsewhere — forum timer updates and the script's own writes cost nothing, while gate unlocks and lazy post rendering still rescan as before. Post metadata extraction no longer forces synchronous layout. The modal closes with `Esc`, and its expand-to-tab control follows the embedded search into its job instead of starting a fresh search. Userscript 1.0.18.

## 0.34.0

- Polish the embedded modal search: the navy chrome bar now carries the radar mark and wordmark with a brand-amber outline around the frame, the compact modal-open button uses a radar glyph derived from the logo, and the embedded send drawer collapses to a single **Send to SABnzbd** action that closes the modal after a successful send — completing the send is the natural end of the modal flow. Userscript 1.0.17.

## 0.33.0

- abook.link releases gain a compact **Search here** button beside **Search in nzb-scout** that opens the search in a modal overlaying the forum page, with a close control, an expand-to-tab control, and automatic fallback to a full tab when embedding is unavailable. The embedded layout hides navigation and posts a close message to the forum after **Send & Close**, so a completed send dismisses the modal in place. Embedding is limited to the abook.link origin by `frame-ancestors`. Userscript 1.0.16.

## 0.32.0

- Jobs opened from abook.link offer **Send & Close** in the send drawer, alongside Send to SABnzbd and Download NZB. The userscript now opens searches with `window.open` so the browser allows the tab to close after a successful send. Userscript 1.0.15.

## 0.31.7

- Userscript 1.0.14 stops re-inserting the rail search button on every scan. The button was detached and rebuilt about 60 times per second on thanked posts, which suppressed real mouse clicks (only fast synthetic clicks landed) and burned CPU continuously.

## 0.31.6

- Userscript 1.0.13 recognizes abook.link releases whose Search and Password fields render as table rows, and the rail search action correctly replaces the Thanked indicator.

## 0.31.5

- History now records and shows the archive password used for each SABnzbd send. The password is stored with the send record and returned only by the history endpoint — job, event, and send responses keep it hidden.

## 0.31.4

- Correct the Direct search API documentation, config example, deployment instructions, and SABnzbd smoke-test examples.

## 0.31.3

- Update the README and user guide with a verified setup-to-download example, archive recovery, and troubleshooting screenshots.
- Expand the GitHub Actions screenshot packs for documentation.

## 0.31.2

- Use the userscript’s page-wide version report to detect installation, and flag missing detection on the User Script tab while its setup page is open.
- Show the Direct search percentage inside a progress ring alongside the worker bars.
- Show the posting date or date range of saved matches in History, and expose exact posting times on result ages.

## 0.31.1

- Keep Direct search progress steady with aligned digits and one decimal place for large counts and elapsed seconds.
- Show a readable posting date and expose the exact UTC time when hovering over the matched article marker.

## 0.31.0

- Choose one to eight workers per local Direct search in Search engine options. The default is four.
- Keep Direct search progress easier to scan with compact header counts. Hover for exact totals.
- Keep the worker bar visible when Direct search finds a post and mark where it matched, with the posting date and elapsed time.

## 0.30.0

- Search local headers with up to four workers. See each worker's scanned range, the total headers searched, percentage, and elapsed time in Search.

## 0.29.1

- Build the container with Go 1.27.5 to include the latest Go security fixes.

- Let local Direct search finish looking through the selected groups and cancel it from Search. Dated live scans still use the configured timeout.
- Show the indexed header scope beside a spinner. If too many articles match, ask for a more specific header without returning a partial NZB.

## 0.29.0

- Preserve failed header ranges when switching to the compact index. Show small coverage gaps and background import failures on Headers.
- Close interrupted search and availability jobs when their state cannot be saved. Record uncertain SABnzbd uploads without resending them.
- Restore SABnzbd sends for the exact search and share status polling across saved sends.
- Expire history and clean up unused NZB cache files while the server is running.
- Require both the main CI suite and the synthetic Usenet-to-SABnzbd test for the exact release tree.
- Update the installation and upgrade guide with screenshots of onboarding, paused sends, archive resume, and userscript updates.

## 0.28.3

- Report an archive run as cancelled if its last in-flight batch was interrupted before it could be saved.
- Verify archive restart and paused SABnzbd sends in the synthetic integration workflow.

## 0.28.2

- Find and reuse matching successful PR checks when GitHub omits them from the status-filtered lookup, avoiding a redundant set of checks and image builds.

## 0.28.1

- The User Script tab shows an amber dot when a newer script is available. Userscript 1.0.12 reports its installed version on any Scout page.

## 0.28.0

- Headers leads with the missing-position count and one fetch action. Small newest-only gaps use catch-up, and historical backfills ask for confirmation.
- Manual archive ranges and idle fetch speed are under Archive tools. Active runs keep their speed and cancel controls in view.
- User Script shows when this server offers a newer script and links directly to the update.

## 0.27.1

- Search activity distinguishes engines stopped by a first hit from engines that never started.
- Onboarding explains pending connection changes more clearly, and retrying a Settings load returns you to the linked control.
- Headers stops showing the last measured archive speed when storage becomes unavailable.

## 0.27.0

- Assign each search engine to Search first, Search next, or Search last in Settings. Engines in the same stage can run together.

## 0.26.0

- Headers shows saved and indexed counts, estimated batches awaiting import, SQLite size, and archive throughput together.

## 0.25.0

- Getting started now checks SABnzbd, Easynews, NNTP, and header archiving and links to the relevant setup or test control.

## 0.24.0

- The abook.link catalogue shows the recent browser sign-in state reported by the updated userscript and provides a Check sign-in link.

## 0.23.8

- History preserves archive passwords when repeating a search. A slow SABnzbd status request no longer delays search updates.
- Settings refreshes connection status after restarting, protects unsaved connection edits, and opens the relevant setup controls from onboarding and the settings finder.
- Headers refreshes coverage after background runs and identifies the active group before you start another run.
- The Send drawer stays usable on short screens. Mobile results clarify availability, and download and catalogue pagination errors appear beside the action.

## 0.23.7

- Settings keeps edits when switching NNTP providers, links directly to sections, and confirms before restarting. Downloads can retry loading SABnzbd categories.
- App navigation and search timing bars fit narrow screens. The Getting started guide has one Start searching action.
- History updates searches as they finish. Archive progress includes skipped failures and keeps them distinct from saved coverage.
- abook.link shows the applied filters and updates the shareable URL when a search is submitted.

## 0.23.6

- The User Script page shows one prominent install action and keeps links to userscript managers visible. Once the script is detected, Reinstall script becomes a secondary link.

## 0.23.5

- Light mode uses slate and white surfaces. Primary actions use violet, warnings get a pale yellow fill in light mode, and progress, success, and errors have consistent accents in both themes.

## 0.23.4

- The Headers activity badge recovers after a temporary connection error, even when the first status check fails.
- Search the abook.link catalogue by board, series, or narrator without entering a title or author.
- Document how to back up, upgrade, and restore an existing deployment.

## 0.23.3

- The User Script page names your browser in a prominent warning when the userscript is undetected. Safari gets its own setup guidance, and the page shows a green confirmation once the installed script reports its version.

## 0.23.2

- The User Script page now shows a prominent warning when the abook.link userscript isn't installed — plain-language setup steps including a note that Safari can't run userscripts — which collapses to a compact installed-version line once the script (v1.0.10) reports in.

## 0.23.1

- Retry failed ranges now starts an archive run for those ranges and keeps unresolved failures visible.
- Find Restart server in Settings search or open it from the pending-restart notice.
- Open the detailed Headers coverage grid on demand. Arrow keys follow the rendered layout.
- Serve the radar favicon from the embedded web server.

## 0.23.0

- Archive runs now subdivide batches that exhaust their retry budget: an exhausted chunk splits into halves that re-enter the fetch queue, recursing down to single-article batches, so scattered dead articles mark failed precisely while neighboring live positions still save. Subdivision is bounded per run and provider-outage aborts still apply.
- Settings → Advanced gains a **Restart server** action: saved changes that need a restart can be applied from the UI. The service drains and exits so the container restart policy brings it back; an active archive run requires confirmation before it is cancelled.

## 0.22.0

- Archive runs no longer stall or die on dead article ranges: a batch that hits transient NNTP failures moves to a deferred queue and the worker keeps fetching later batches, revisiting deferred work when its backoff elapses. Batches that exhaust their retry budget are marked failed and the run continues; consecutive failures or session-level outages still abort the run so a sick provider cannot poison the index. Deferred batches show in the activity feed and a "Batches deferred" total.
- The archive throughput chart's axis labels no longer clip off the chart edges.
- Release pipeline: CI image jobs stage release-candidate images and the publish job promotes them, so versioned releases skip the rebuild when the tagged tree matches CI evidence.

## 0.21.0

- Archive runs now show each fetch worker's live state on Headers: waiting for a batch, connecting, fetching, retrying with a countdown, writing, or retiring — one line per worker with its chunk, attempt, and last error. In-flight grid cells also name their worker.

## 0.20.1

- CI checks now run as four parallel jobs (Go, web UI, amd64 image, arm64 image) instead of one serial job, cutting pull-request verification from ~10 to ~4 minutes. No application changes.

## 0.20.0

- Archive runs now report what they're doing: a phase label (connecting, checking saved ranges, fetching, finishing), per-chunk attempt count and last error on in-flight ranges, and a live activity feed of recent batch events — completions with counts and duration, retries with backoff, and failures — on the Headers cards.
- The service logs each archive retry and batch completion through its structured logger, so `docker logs` preserves the dead-zone history after the status feed rolls over.

## 0.19.0

- Fetch speed can be changed during a running header archive: the Headers selector stays enabled mid-run and applies immediately — growing adds workers for unclaimed batches, shrinking lets in-flight batches finish before retiring. Auto mode adapts from the live worker count when resumed.
- The archive throughput chart now draws one bar per status poll, so stalls appear as gaps and bursts as teeth instead of a smoothed line.

## 0.18.0

- Header archive runs can fetch batches through concurrent NNTP sessions. The run controls offer a Fetch speed choice — Auto (default) ramps workers while batches succeed and backs off on transient failures, or a fixed count — and the coverage grid highlights every in-flight range.
- The Headers throughput chart is now full-width with labeled axes, gridlines, and a current/peak readout.
- Navigation labels the NZB header search as **NZB Search** to distinguish it from the abook.link catalogue.
- New read-only MCP endpoint at `/mcp` for MCP clients: `header_search`, `abook_search`, `archive_status`, and `job_status` tools.

## 0.17.0

- While a header archive run is active, the Headers coverage grid highlights the article range currently being fetched, updating as each batch completes.

## 0.16.0

- Headers tab rebuilt as per-group status cards: saved positions, coverage, and failed ranges visible at a glance; all archive actions on one row; a throughput graph during runs; failed ranges marked on the coverage bar and in a dense saved/failed/missing grid across the provider's whole range; storage summary condensed to a strip.
- The abook.link tab reads search filters from the URL (`title`, `author`, `narrator`, `series`, `board`) and `auto=1` runs the search directly, so catalogue searches are shareable links.

## 0.15.0

- Header archive runs now keep a local range index: coverage loads instantly instead of rescanning every saved batch, ranges that exhaust their NNTP retry budget are marked failed and skipped by later runs, and a Headers control clears failed marks to retry them. NNTP dial timeouts now count as transient and retry within the same budget.

## 0.14.1

- Removed the forum account sign-in test and board picker; the abook.link catalogue board filter now takes a typed slug.
- The abook.link userscript (1.0.9) reports its installed version on the User Script page.

## 0.14.0

- The abook.link userscript (1.0.8) shows a sign-in prompt on the forum's not-found page when you're signed out and returns you to the discussion after login.

## 0.13.1

- Header archive runs now retry transient NNTP failures on a fresh connection for up to 30 minutes per batch before stopping, and the Headers status shows the actual error.

## 0.13.0

- The abook.link userscript (1.0.7) swaps the **Thanked ✓** marker in a post's details rail for a **Search in nzb-scout** button when the post has a single release.

## 0.12.5

- CI now publishes fixture screenshots on successful pull requests and captures more onboarding, search, history, and abook.link states.

## 0.12.4

- Find the abook.link connection card when searching Settings for its name, developer key, or forum account.
- Keep userscript screenshot previews inside the viewport and dismiss them with Escape.
- Clarify the userscript install shortcut on Search and use the radar icon in the browser tab.

## 0.12.3

- Linked to the official Violentmonkey and Tampermonkey installers from the User Script page.
- Added screenshot previews to all four User Script walkthrough steps and refreshed the matching README images.
- Kept engine badges on one line in History and search results.

## 0.12.2

- See the scopes on your abook.link developer key. Test your forum account to load visible boards into the catalogue filter.
- Expanded integration screenshots using a public-domain Alice in Wonderland fixture, from setup through search history.

## 0.12.1

- Save the abook.link developer key through Connection setup. The catalogue tab links to setup when it needs a key and reminds you to sign in to the forum before opening results.

## 0.12.0

- Search the abook.link catalogue by title or author and open the original discussion. Configure a read-only developer key to enable catalogue lookups.

## 0.11.11

- See saved headers under their actual posting months on the Headers calendar. The article-position bar keeps its exact saved and unsaved counts.

## 0.11.10

- See how many indexed headers Direct search is looking through. Live NNTP scans show the percentage of article positions checked.

## 0.11.9

- See one tick per year in the Headers retention timeline, with fewer labels on narrow screens.

## 0.11.8

- See archive controls, progress, and coverage directly on Headers. Open Archive tools for sampling, index maintenance, and saved dates.

## 0.11.7

- Reopen the Search guide directly at `/getting-started`.

## 0.11.6

- Open Search on a new browser for a short guide to searching and optional connection setup. Reopen it any time from Settings.

## 0.11.5

- See the abook.link board in the Send drawer and remember a selected SABnzbd category for that board. Saved board mappings take effect immediately.

## 0.11.4

- Save or discard Settings edits from a bar that stays in view while scrolling.

## 0.11.3

- See the archive download rate and estimated time remaining after new batches start saving.

## 0.11.2

- Index saved headers automatically when an archive is configured. Existing explicit opt-outs still apply.

## 0.11.1

- Open the original abook.link post or board directly from Search.

## 0.11.0

- Search imported headers and download or send NZBs from regular Direct search without a date. Dated links still search the provider live.

## 0.10.5

- Open the originating abook.link forum from History and preselect a SABnzbd category for that forum using mappings in Downloads settings.

## 0.10.4

- Schedule header catch-up nightly or weekly at a local time you choose, and see the current time in that zone. Existing nightly schedules still default to midnight UTC.

## 0.10.3

- See saved coverage and storage totals update during an archive run, including small ranges at either end of the timeline.
- Show the run-size selector alongside Archive recent and Continue older when no run is active.

## 0.10.2

- Open the original abook.link post from History for searches started with the updated userscript.

## 0.10.1

- Streamline Search by moving the group controls into Search engine options and removing the date field. Dated links and saved searches still support live Direct search.
- Read the Headers retention timeline from newest on the left to oldest on the right.

## 0.10.0

- New header indexes use a compact SQLite format. Rebuild an existing header index from Headers and keep using it until the new index is ready. The original index and archive files stay on disk.

## 0.9.13

- Choose which live SABnzbd categories appear in the Send drawer from the new Downloads settings section.

## 0.9.12

- See which engines found each post directly in Search. Merged posts show every contributing engine.
- Recognize NZBIndex, BinSearch, and Easynews by their icons in the search engine timeline.

## 0.9.11

- See saved positions and gaps on a retention timeline, with monthly header counts available on demand.
- See the numeric percentage of article positions processed during archive runs and in the Headers navigation ring.
- Open Headers to load group coverage, archive status, and saved date information automatically.

## 0.9.10

- Opt in to importing saved batches into the local SQLite header index automatically. Imports catch up after restart and continue during long archive runs.

## 0.9.9

- Optionally limit NZBIndex and BinSearch to your selected newsgroups. Easynews and NZBKing are skipped while the limit is active.
- Show the age of Easynews results when the provider supplies a posting timestamp.

## 0.9.8

- Choose configured Direct search groups with checkboxes. A single group is used automatically. Existing search links and saved searches keep their original group overrides.
- Improve the contrast between newsgroup headings and controls on Headers in the light theme.

## 0.9.7

- History shows a distinct badge for every search engine that found results and a red badge for failed searches.

## 0.9.6

- Schedule new header downloads every 30 minutes or nightly at midnight UTC. Scheduled runs start from your saved batches and reuse completed work after a restart.

## 0.9.5

- Choose **Archive all** to save all retained header positions reported by your provider at the start. Cancel or rerun without downloading completed batches again.
- See progress while saved batches are checked and reused.

- See why Continue older is unavailable until a group has saved batches.

## 0.9.4

- Continue archiving older headers in bounded runs. Completed batches are reused after cancellation or restart.
- Archive folders now use `<group>/<provider>/`. Follow the [one-time folder move](docs/user-guide.md#move-an-existing-header-archive) to keep batches saved by earlier releases.

## 0.9.3

- Import your saved NAS header batches into a local SQLite index without downloading them again.
- See indexed headers, elapsed import time, and SQLite disk usage. Preview individual matching articles without entering a date.

- See YAML configuration keys in blue alongside violet environment variable names.
- Publish Docker images only for versioned releases, removing the separate build on merge.

## 0.9.2

- Choose a Direct search provider from a dropdown that shows its server hostname.
- See the configured archive directory under Settings → Advanced → Storage.
- See your saved newsgroups in Search. The live post-date window controls are under Advanced tuning.
- Publish Docker releases sooner when the same code passed pull request checks.

## 0.9.1

- See elapsed archive time and a running indicator on any tab. Storage totals refresh when a run stops.
- Load a calendar of saved headers from your existing archive files.
- Read a short explanation on Headers. Environment variable names use the same accent across the app.

## 0.9.0

- Use the Headers tab to check provider coverage and sample headers.
- See available space and saved batches when a header archive is configured.
- Save up to one million recent article positions in resumable batches on your archive mount.
