# UI design

## Brief
- **Who:** one or two people running a home server, usually opening the app from a shared link, sometimes on a phone.
- **The job:** paste or receive a header, watch every engine hunt for it, pick the post, and send it to SABnzbd. A good session takes under ten seconds.
- **Character:** a scout working at night. It's quiet until it finds something, then unmistakable. The UI should feel like an instrument, not a dashboard.

## Design principles
1. **The sweep is the visual focus.** Give search progress a dedicated panel with a visible time grid, clear lane states, and reserved space as results arrive. Keep other surfaces quiet and easy to scan.
2. **Color signals intent.** Use violet for primary actions, selection, and focus. Use amber for warnings and paused downloads, blue for activity and archive coverage, green for confirmed outcomes, and red for failures and destructive actions.
3. **Usenet data looks like data.** Headers, subjects and message IDs are set in the mono face. Everything a person reads (labels, buttons, messages) is in the sans. Mono is never used for labels.
4. **Rows, not cards.** Results are a table on desktop and a list on phones. There are no card grids.
5. **The URL is the state.** What's on screen can always be shared as a link (api.md §Query-string entry points).

## Colour
Dark is the default. Light follows `prefers-color-scheme`, with a manual override saved in `localStorage`.

| Token | Dark | Light | Use |
|---|---|---|---|
| `--petrol` | `#111728` | `#F5F7FB` | page background |
| `--petrol-raised` | `#1A233A` | `#FFFFFF` | cards, drawers, and light navigation |
| `--surface-subtle` | `#232E49` | `#EDF1F7` | inset inputs and table headers |
| `--line` | `#354361` | `#DCE2EC` | 1px borders, lane tracks, dividers |
| `--bone` (text) | `#F4F2FF` | `#21253B` | primary text |
| `--lichen` (muted) | `#B2BDD7` | `#555F7A` | secondary text, idle lanes, metadata |
| `--action` | `#C0AFFF` | `#6046BB` | primary buttons, active navigation, and focus |
| `--timeline` | `#8EA9FF` | `#465FAE` | engine progress, archive activity, and coverage |
| `--sodium` | `#F4B740` | `#9A6400` | warning accent |
| `--sodium-wash` | `#352B1C` | `#FFF4CE` | solid warning background |
| `--verdigris` (ok) | `#5FC1A0` | `#1F7A5C` | completeness ≥ 99.5%, SAB completed |
| `--signal` (error) | `#E5533D` | `#B8321F` | errors, incomplete check, SAB failed |

- **Surface and status tints:** use neutral light panels and inputs. Reserve tinted violet surfaces for actions and active navigation. Found lanes and installed confirmations use a green tint. Dark-mode error text uses `#FFA693` for contrast. Engine badges keep distinct, labeled source accents.
- **Contrast:** every text/background pair must meet WCAG AA (4.5:1 for body, 3:1 for large text and UI). The light-theme accents are darkened for this reason. CI verifies contrast (testing.md).
- **Degraded state:** amber-ish "degraded" (90–99.5%) uses `--sodium` with a dashed outline, so it's distinguishable from a found state without relying on colour.

## Typography
The frontend bundles the Archivo and Martian Mono WOFF2 assets from Fontsource with their SIL Open Font licenses.

| Role | Family | Setting |
|---|---|---|
| Interface (labels, body, buttons, messages) | **Archivo** (variable, width 62–125) | normal width and tabular numbers, weights 400/600 |
| Wordmark and page titles | **Archivo** | medium width, weight 750–800, tracking −0.035em |
| Usenet data (header input, subjects, message IDs, groups) | **Martian Mono** | weight 400; 500 for header input |

**Scale:** base 15px, line-height 1.45, ratio 1.25.

| Step | Size | Use |
|---|---|---|
| `--t-small` | 12px | table metadata, hints |
| `--t-base` | 15px | body, table cells, inputs |
| `--t-lead` | 19px | lane summaries, drawer titles |
| `--t-title` | 27px | page titles (History, Settings) |
| `--t-hero` | 29px | the header input |
| `--t-mark` | 39px | heading on the empty search page |

- **Numbers:** sizes, counts, durations and percentages use `font-variant-numeric: tabular-nums`, so lanes and columns don't jitter while updating.
- **Line length:** prose such as help text and empty states is capped at 68ch.
- **Not allowed:** all-caps labels, eyebrow labels above headings, emphasising single words in a different colour, and `→` glyphs on buttons.

## Space, shape, elevation
- **Spacing:** a 4px base, using steps 4, 8, 12, 16, 24, 32 and 48.
- **Radius** follows hierarchy rather than one value everywhere:
  - inputs and buttons: 8px
  - drawers and primary panels: 14px
  - status pills: fully rounded
  - lane tracks: 2px
  - table rows: 0 inside a rounded surface outline
- **Elevation:** separate surfaces with borders and progressively raised backgrounds. Use restrained shadows for the drawer and primary panels.
- **Focus ring:** 2px `--action` with a 2px offset, on every interactive element, visible only on keyboard focus (`:focus-visible`).

## Layout
- Left-aligned workspace, max width 1280px, with 24px gutters (16px on phones). Use a narrower measure for the idle search form. Pair connection summaries on wider Settings screens and stack them in the same reading order on phones.
- **Breakpoints:** `sm` < 640, `md` 640–1023, `lg` ≥ 1024.
- **App bar:** stays visible at the top while scrolling. It holds the wordmark on the left, then navigation with a distinct selected state. On phones, navigation moves to a bottom tab bar padded for the safe area.
- Rotate the radar sweep once when the logo link receives pointer hover or keyboard focus. Keep the logo still with reduced motion.
- Show the running build version beside the wordmark across Search, History, Settings, and User Script. Label stable releases as `Version X.Y.Z`. Show a short commit for development builds when available.

### Search, empty (lg)
```
┌──────────────────────────────────────────────────────────────────────────┐
│ nzb-scout        Search   History   Settings   User Script               │
├──────────────────────────────────────────────────────────────────────────┤
│                                                                          │
│  Search Usenet                                 (heading, --t-mark)       │
│  Find a Usenet post by its header and send it to SABnzbd.                │
│                                                                          │
│ ┌──────────────────────────────────────────────────────────────────────┐ │
│ │ Header                                                               │ │
│ │ ▌b7Kq2LmZx9Pw4T                                     (mono, --t-hero) │ │
│ │──────────────────────────────────────────────────────────────────────│ │
│ │ Title [                    ]  Password [          ◉]                  │ │
│ │ Search engine options                                                │ │
│ │                                                   [ Search ]         │ │
│ └──────────────────────────────────────────────────────────────────────┘ │
│  Paste an nzblnk:// link anywhere to fill this in.                       │
└──────────────────────────────────────────────────────────────────────────┘
```

### Search results (lg)
Search result rows show one badge per contributing engine below the subject, including every source of a merged result. Explain that merged results share message IDs. Use the same names and accent colors as History and let badges wrap. The search summary leads with the title when supplied and shows the Usenet header below it. Keep the engine timeline open during a run and when an engine filter is active. Show the search outcome first when no results were found. After a miss, keep the engine diagnostics available and offer a short fallback to review the results or try another header.
Offer an optional **Max results** number in Search engine options. Leave it empty for no additional cap and explain that reaching the cap can omit later matches or engine coverage. When a job reports `resultsTruncated`, show a notice that the result limit was reached and additional matches may be missing.

Paginate sorted matching rows with 50 rows per page by default. When results span more than one page, offer 25, 50, and 100 rows per page, show the visible range and filtered total, and provide **Previous** and **Next** controls with the current page number. Apply the existing engine filter and sort across the complete result list before pagination so page boundaries do not change ordering semantics. Keep the total result count visible; pagination only limits the rows present in the document. Reset to page one for a new or repeated search, when the engine filter changes, or when the page size changes. Clamp the page when live updates or filtering reduce the page count.
```
┌──────────────────────────────────────────────────────────────────────────┐
│ nzb-scout       Search   History   Settings   User Script                │
│                                                                          │
│ Some Show S01E01                               [Edit] [Search again]     │
│ Usenet header b7Kq2LmZx9Pw4T                                             │
│                                                                          │
│ ▸ Search engines                                                         │
│                                                                          │
│ 3 posts found                                           Sort: Newest ▾   │
│ Subject                  Size     Files   Age   Availability   Actions   │
│ Some.Show.S01E01…         4.21 GB  63      3 d   [Check availability]    │
│ [Send to SABnzbd] [Download NZB]                                         │
└──────────────────────────────────────────────────────────────────────────┘
```

### Search results, phone (sm)
```
┌────────────────────────────────────┐
│ nzb-scout                          │
│ Some Show S01E01                   │
│ Usenet header b7Kq2…               │
│ [Edit] [Search again]              │
│                                    │
│ ▸ Search engines                   │
│                                    │
│ 3 posts found                      │
│ Some.Show.S01E01…                  │
│ 4.21 GB, 63 files, 3 d old         │
│ [ Send to SABnzbd ]                │
│ [Download NZB]   [Check …]         │
│                                    │
│ Search  History  Settings  Script  │
└────────────────────────────────────┘
```

## Sweep (engine board)
This is the signature element. Each engine is one horizontal lane: the engine name, a track, and a one-line summary. Where a bundled favicon is available, show it decoratively beside the engine name. Serve these icons with the app and always show the text name.

- **Time axis:** lanes that show elapsed time share the same x-axis. The scale starts at 0–3 s and widens in steps (10 s, 30 s, 2 min, 10 min) so the slowest running lane always fits. Faint `--line` ticks label the axis.
- **Direct search:** while preparing an archive lookup, show a spinner. In Search engine options, offer one to eight Direct search workers with a default of four when searching saved headers. During an archive lookup, show a divided progress bar with one section and progress pointer per active worker. Show elapsed time, committed headers searched, and total indexed headers. Show the percentage inside the same progress ring used by the Headers tab. Use compact counts with one decimal for large values, show exact counts on hover, and use fixed-width digits and stable slots for the live counts, percentage, and elapsed seconds. When Direct search returns a post, keep its group's worker bar visible and mark an article from the first assembled result with a green arrow. Show the result's posting date with a Posted label and show the elapsed search time. Show the exact posting timestamp on hover over a result's age when known. The green arrow and result status expose the exact Usenet posting timestamp in UTC on hover. If multiple groups are selected the bar represents the current group and the counts cover the whole search. Let the user cancel a running search. When a Direct-only search fails, its engine row provides the specific message. Live scans show a percentage of article positions once the date window is located. Use a steady indicator with reduced motion. When the search finishes, show its result and elapsed time.

| State | Track | Summary text (examples) |
|---|---|---|
| queued | empty `--line` track | Waiting |
| searching | `--timeline` fill growing with time, with a 2px head that moves | Searching… |
| found | `--verdigris` fill to the stop time, `--success-wash` behind the lane | Found 3 in 1.4 s |
| none | `--lichen` solid to the stop time | Nothing found in 2.1 s |
| error | `--lichen` to the stop time, ending in a `--signal` cap | NZBIndex didn't respond in 30 s. Try again |
| skipped (first hit) | solid `--line` if stopped, dotted `--line` before starting | Stopped, NZBIndex found it / Skipped, NZBIndex found it |
| skipped (validation) | dotted `--line` | Needs a date for a live scan or indexed headers for a selected group |
| disabled | dotted `--line`, name in `--lichen` | Add the required account credentials in config to use this |

- **Interaction:** clicking a lane filters results to that engine, and clicking again clears the filter. Lanes are buttons with `aria-pressed`.
- **Motion:** when the first lane hits, its fill **locks**. The green fill sweeps from the head back to zero over 240 ms (ease-out), and the lane's wash fades in. The drawer and controls can use short transitions for user actions. Idle surfaces stay static.
- **Reduced motion:** with `prefers-reduced-motion`, nothing moves. Tracks show static fills, and the searching state shows an elapsed-seconds counter instead of a moving head.
- **Screen readers:** an `aria-live="polite"` region announces each lane's final summary once.

## Components
| Component | Notes and states |
|---|---|
| **HeaderSlip** (QueryForm) | Expanded while idle, and collapses to one line once a job runs. Clicking **Edit** expands it again. Header field: mono `--t-hero`, autofocus, `spellcheck=false`, `autocapitalize=off`. The optional NZB archive password is visible in its input. **Search engine options** holds engine checkboxes, **Stop at first hit**, and the group controls. Enable Direct search when a selected group has indexed headers or a supplied date enables a live scan. Show supplied dates read-only. Explain how to import headers when the selected groups have none indexed. ⌘/Ctrl+Enter submits. The URL updates with `replaceState` while typing. |
| **NzblnkPaste** | Listens for a paste anywhere. If the text starts with `nzblnk://`, it fills the form, runs the search, and shows the toast "Filled from nzblnk link". |
| **Sweep / Lane** | As above. |
| **ResultsTable** | Sticky header, sortable columns (Newest, Size, Files, Completeness). Subject in mono, with the header substring highlighted by a violet underline. Rows expand inline to show poster, groups, source engines, per-provider check bars and actions. Keyboard: `j` / `k` move, `Enter` opens send, `c` checks, `d` downloads. |
| **CheckBadge** | `Check availability` (a ghost button) → `Checking 34%` → `99.8%` (verdigris), `94.1%` (sodium with dashed outline), or `61.0%` (signal). Open a report to see the per-provider breakdown. |
| **SendDrawer** | A right-side drawer on `lg`, a bottom sheet on `sm`/`md`. Show the abook.link board when known and an unchecked **Remember this category for this board** option when a live category can be remembered. Fields: Name (default title), optional visible NZB password, Category (live SABnzbd choices, optionally limited in Downloads), Priority (Default, Low, Normal, High, Force), Start paused (switch). Primary: **Send to SABnzbd**. Secondary: **Download NZB**, with an **Include archive password in downloaded filename** option. When the job carries an abook.link source permalink, offer **Send & Close** between them: it sends and then asks the browser to close the tab, since userscript-opened search tabs are script-closable. When the browser refuses the close, the drawer still closes and the job page shows the sent record as usual. `Esc` closes it. Focus is trapped while open and returns to the row on close. |
| **SabStatusPill** | Sits on the row after a send. It shows Queued or Downloading 34% (blue), Paused (amber), Completed (green), or Failed (red), polling every 3 s and stopping at a final state. Clicking it opens SABnzbd in a new tab, if `sabnzbd.url` is browser-reachable (a config flag). |
| **Toasts** | Bottom-left on desktop, top on phones. They auto-dismiss after 5 s, but errors stay until dismissed. At most three are shown. |
| **EmptyState** | Text and one action, with no illustrations. |

## Pages
- **Search:** show the [first-visit guide](onboarding.md) on plain Search and keep the form usable. Keep **Getting started** available in Settings. Keep the required header and the primary Search action prominent. Explain NZBLNK pasting next to the header and mark the archive name and password as optional. Offer expandable URL examples in a nearby panel with a URL-encoded title, optional NZB password, and `auto=0` for reviewing the filled form. Show links to the original abook.link post and its board when they are part of the search. Show the links in both the form and the result summary; validate incoming links before rendering them.
- **History:** lead each saved job with the title and show its monospaced header below when it differs. Keep the date, search outcome, SABnzbd status, and row actions in view. Show each send's archive password beside its name in a compact code style when one was used. If the saved query has an abook.link permalink, show an **Original post** link below the search details and preserve the permalink when searching again. Add a separate abook.link forum link when a board slug is saved. Show one labeled badge per engine that found results in a completed search. Use saved result sources and successful engine counts, then fall back to the selected engine for older entries. Use a distinct accent for each known engine and a red Failed badge. Keep Searching, Cancelled, and Nothing found for their corresponding outcomes. Let badges wrap on narrow screens. Keep the filter near the list and require confirmation before clearing finished searches.
  - **Clear history** confirms permanent deletion of all finished searches across filters and explains that the old job links will stop working. Already queued SABnzbd downloads stay in SABnzbd. After success, reload the unfiltered history. If work is still active, show the retryable API error.
- **Settings:** shows the effective configuration and lets you edit YAML-backed, non-secret fields. Each field shows its source. Environment and flag overrides are locked and labeled. Credentials show whether they are set. Keep Save changes and Discard edits in a bar below the app navigation while there are drafts. Show save feedback in the same bar. After saving, show which changes are pending restart and keep the active values visible until restart.
  - **Connection setup:** searching and exporting are available immediately. Offer optional SABnzbd, Easynews, NZBKing and NNTP setup from Settings. An administrator enters the setup key to check a selected SABnzbd address, test credentials before saving, or import server details after saving a connection. Suggest Docker service and host addresses while accepting a manually entered address. Show exact YAML paths and environment variable names for locked and missing deployment-managed fields. Keep saved credentials out of form values.
  - **Build information:** the shared app bar shows the version and the Settings footer shows the commit and build date from `GET /version`.
  - **Engines:** order, on/off with `disabledReason`, health (last success, median time), and **Test** buttons.
  - **Providers:** host, connections, **Test connection**.
  - **SABnzbd:** URL, reachable yes/no, categories.
  - **Shortcuts:** the bookmarklet as a draggable link, a **Register nzblnk handler** button, and copyable example URLs for `/search?…` and `/api/v1/search?…` built from `server.base_url`.
- **User Script** (`/user-script`). Show the nzb-scout destination and provide a ready-to-install abook.link userscript. Use the configured public origin when present and the current request origin otherwise. After you manually thank a post, the script adds an amber **Search in nzb-scout** button with the radar icon beside **Unlocked**. When the post's showcase rail shows the thanked marker and that post contains exactly one release, the script replaces the marker with a matching button; posts with several releases keep only the per-release buttons. Allow the button to wrap on narrow screens. If an unlocked release has a recognized Search or Code field and no status row, place the button under that field. Clicking the link opens the search in a new tab with `window.open`, so the tab stays script-closable for **Send & Close** after the flow navigates. Beside it, a compact secondary button opens the same search in a modal overlaying the forum instead. The modal is a dimmed backdrop with a centered frame sized near the viewport, outlined in the brand amber with a navy chrome bar carrying the radar mark and wordmark beside a close control and an expand-to-tab control that reopens the frame's current location in a full tab and dismisses the modal. The embedded app reports its navigation over the bridge so the control follows the search into its job rather than restarting it. `Esc` dismisses the modal. The compact modal-open button carries a small radar glyph derived from the logo. The frame loads the search URL with `embed=1`; when it fails to signal readiness within a few seconds, the modal falls back to opening the tab. The embedded app hides its top navigation and reduces outer padding, posts a readiness message when loaded, and simplifies the send drawer to a single **Send to SABnzbd** action that posts a close request to the embedding page after a successful send rather than closing a tab, since completing the send is the natural end of the modal flow. Outside the embedded layout, **Send & Close** remains a separate action beside the plain send. The userscript closes the modal on its close control, on backdrop selection, and when a same-origin close request arrives; it ignores messages from other origins. Scanning ignores mutations inside the script's own injected UI and text mutations outside release gates, so forum timer updates and the script's own writes do not reparse the page. Sending a result to SABnzbd requires a separate action. Pass the optional NZB password when present. Read labeled title and author lines in the release's General Information first and use the existing discussion heading and author metadata for missing fields. Detect release blocks that render after navigation or unlock. Attach a canonical discussion URL, using the containing post’s number when available. All books from a shared post use that post’s permalink. Attach the exact assigned board when the current discussion identifies one. When a discussion link shows the forum's not-found page while the browser is signed out, replace it with a sign-in prompt that returns to the discussion after login; leave the page alone for signed-in members.

Use a distinct installation panel on the User Script page, with the destination next to the install link. Show a pale yellow Warning box in light mode and a muted amber Warning box in dark mode above the violet install button if this page receives no userscript report after a short detection window. While this page shows the warning, put an amber exclamation icon with an accessible description on its navigation link. Explain how to check an already-installed script in the manager and reload the page. Name the detected browser when available and offer userscript manager links in the warning. Keep Install abook.link script as the single primary action below it. For Safari, explain that the nzb-scout userscript setup has not been verified and link to Tampermonkey for Safari. When the script reports its version, compare it with the version bundled with this server. If an update is available, show both versions and provide Update script. Show a small amber dot with an accessible update description on the User Script navigation link. The browser remembers its last reported version for this origin. Userscript 1.0.12 and later report on every Scout page. Use that report for the installation panel as well as navigation, including when it arrives before the panel renders. A remembered version alone does not confirm the script ran on this page. Older scripts first report on the User Script page. Otherwise show a green installed confirmation and a secondary Reinstall script link. Link to the official userscript manager download pages and explain updates in a short disclosure. Show the four walkthrough steps with screenshots that preview on hover or keyboard focus. Keep the preview inside the viewport and dismiss it with Escape. Selecting the link opens the screenshot at full size. Label the Search shortcut for the userscript as an installation link. Serve the radar mark for the browser tab at `/favicon.svg` in both development and the embedded app.

When an unlocked block contains several releases, put a search button beside each release's own search key. For a series layout with per-book tables, use the book heading and associate a password only with its own release. Treat a **Code** box introduced by **Password** as the password field. Recognize Search, Code, and Password rows when the forum renders the unlock fields as a two-column table instead of paragraphs and preformatted blocks.

Show **Download NZB** on each result. When SABnzbd is configured, **Send to SABnzbd** is the primary action. Show why completeness checks are unavailable when there is no enabled check provider, and keep past check reports readable. Settings distinguishes an optional service that is not configured from a configured connection that returned an error.

Settings shows one section at a time. **Connections** covers NNTP, Easynews, NZBKing and connection setup. **Downloads** covers SABnzbd status, defaults and visible categories. **Search & engines** covers engine diagnostics, indexer settings, common search defaults and completeness. **Direct search** covers the default groups, provider and scan settings. **Advanced** covers storage, history, server and logging settings, plus a **Restart server** action that applies saved changes awaiting restart. Find a setting can find the action by its label. When saved changes await restart, offer a direct shortcut to the Server panel from other Settings sections. The action remains available on demand. It warns that in-flight archive runs, searches and uploads are cancelled and that the deployment must run under a restart policy, requires confirmation before restarting and asks again before cancelling a running archive, then shows a restarting state while it polls a health endpoint until the service returns and reloads settings. **Shortcuts** covers search links, the bookmarklet and protocol registration. **Find a setting** filters configuration by label or key across sections and includes the abook.link connection card for matches such as abook.link, Developer key, and Forum account. Keep draft values as the user switches sections or filters the list.

Under **Settings → Direct search**, show **Search groups** first. In the search form, show a single configured group as read-only. For multiple configured groups, show ordered checkboxes with all groups selected by default. Keep at least one selected. If no groups are configured, link to Settings. A link or saved search with groups outside the configured selection can still use its original groups. Show those groups read-only with an action to return to the configured defaults. Make Direct search selectable when the selected groups include imported headers, or when a dated link or saved search enables a live scan. Offer **Limit indexers to search groups** as an opt-in in Search engine options. Describe that NZBIndex and BinSearch are restricted and Easynews and NZBKing are skipped. Guard enabling the limit when no group is available and show the saved group limit on the results page.

Use a side navigation on wide Settings layouts and a compact section grid on narrow layouts. Show the default groups, a provider selector with server hostnames, and the enable control when Direct search opens. Put the date window for live scans and other scan tuning behind **Advanced tuning**. Show the deployment-managed header archive directory under **Advanced → Storage**. The settings finder can still surface each tuning field while the disclosure is closed.

On Headers, present each group as a compact status card. The card header shows the group name with inline status chips for saved positions, retention coverage, failed ranges, and any active run. Lead with the current number of missing positions and one fetch action. Fetch a small gap at the newest end with the catch-up path. Confirm a large or historical backfill, including the first full archive. Show when the archive is up to date. Offer Refresh coverage separately. Put manual range controls and idle fetch speed under Archive tools, and keep cancellation and live fetch speed visible during an active run. Show live progress and run totals inline while a run is active, including a labeled throughput chart of headers per minute sampled from progress polls, with axis values and a current/peak readout for the duration of the run. Surface failed ranges as a warning strip with the last error and a retry action, not a buried list. Keep the article-position coverage bar visible and mark failed ranges on it with a distinct warning treatment so dead zones are visible at a glance. Below it, offer a collapsed **Coverage grid** disclosure. When open, render a dense coverage grid of the provider's whole article-position range: one cell per uniform position bucket sized so the full retention fits roughly 10,000–20,000 cells. Color cells by state — saved, failed, or not yet archived — and show partial coverage within a bucket by cell intensity. Failed cells use the warning accent. Hovering or focusing a cell shows its position range, state, covered share of the bucket, and last error when failed. Stored size stays at the dataset level; per-cell byte counts would need chunk-level data the inventory does not expose. The grid complements the coverage bar and monthly counts; it derives entirely from saved ranges, failed ranges, and provider bounds already loaded for the page. While an archive run is active, highlight the positions currently being fetched on the grid with a distinct active treatment so users can see where the run is working. The run status reports every in-flight article range for this purpose. Arrow-key navigation follows the number of rendered columns. The run controls include a fetch-speed selector: fixed worker counts or Auto, which adapts concurrency to provider responses and is the default. The selector stays enabled during a run and applies the new speed immediately, reflecting the server-confirmed mode rather than the pending choice. Show the effective worker count while a run is active. While a run is active, show a compact live activity feed of the most recent chunk events from the run status — completions with header counts and duration, retries with attempt number and last error, and batch subdivisions with their child ranges — so a stalled or retrying fetch is visible without expanding tools. Show the run's current phase from the status as a short label near the progress readout (for example checking saved ranges versus fetching batches) so the stage is obvious at a glance. In-flight ranges that are retrying show their attempt count and last error alongside the range. During the fetch phase, show a compact per-worker status strip — one line per worker naming its stage (waiting, connecting, fetching, retrying with countdown, writing, retiring) and its current chunk — so each session's state is visible at a glance. Offer an explicit action to load the saved-date calendar and monthly counts for a group with saved batches. Collapse sampling and SQLite index controls into a single **Archive tools** disclosure. When the archive is ready, show groups before storage. Replace the storage panel's per-dataset list with a compact summary strip (mount state, free space, archive size, group count) since each card already reports its own saved positions. Use a near-white group surface and a neutral inset for the group heading and metrics in light mode.


Settings puts a labeled information button beside options that need explanation. It opens accented help below the label on click, tap or keyboard activation. Each explanation stays open until its own button closes it while you use Settings. Across the web UI, display environment variable names with the action color. Use the blue accent for YAML keys and entry names in settings and connection setup.

In Settings, show Direct search groups in priority order with controls to add, remove, and reorder them. Accept pasted comma-separated names. Each group has an explicit **Check coverage** action using the selected configured provider, including for unsaved groups. Show the provider's estimated article count and any oldest and newest header dates observed. Identify empty groups, missing dates and interrupted samples. Once a provider's overview method is known, show it alongside the provider in Connections and in the connection test result. If an HTTP gateway error arrives without an API message, point to the app and reverse proxy logs.

Offer **Sample headers** on each configured Direct search group. Let users choose a bounded recent sample of 1,000, 5,000, or 10,000 article positions. Show usable rows, scan size, elapsed time, measured size and an estimated uncompressed size for the group when the sample contains usable rows.

When browser connection editing is disabled, show **Setup key required** and put the instructions under **Configure a setup key**. Keep the disclosure and option information buttons usable by keyboard and touch.

Use violet badges for deployment-controlled settings and blue for fields loaded from the configuration file. Keep the source label visible. Show configured secrets with a green **Set** status and keep the secret value hidden.
- **Job permalink** (`/jobs/:id`): the same view as Search, read from the stored job. If the job is still running, it attaches to SSE.

## Copy
Plain verbs, sentence case, and an action keeps its name throughout the flow.

| Moment | Text |
|---|---|
| Primary search button | Search |
| Send button / toast / pill | Send to SABnzbd / Sent to SABnzbd as "<name>" / Queued |
| No results, direct search unused | Review the engine results or try another header. |
| No results, everything ran | Nothing found. Check the header for typos. Direct search can only find indexed headers or articles inside the supplied date window. |
| SAB unreachable | Can't reach SABnzbd at <url>. Check that it's running and that this host is on its host whitelist. |
| SAB rejected | SABnzbd refused the NZB: "<sab message>". |
| Check incomplete | Only 61% of articles are on primary. It will likely fail to repair. |
| Missing header | Enter a header to search for. |

Errors don't apologise. Every error says what happened and what to do next.

## Accessibility and quality floor
- Works fully by keyboard, with a visible `:focus-visible` ring and a skip link to the results.
- Meets AA contrast (above), and status is never conveyed by colour alone: the summary text and dashed or dotted track styles carry it too.
- Touch targets are at least 44px on `sm`.
- `prefers-reduced-motion` and `prefers-color-scheme` are respected.
- Works at 320px wide with no horizontal scroll, except in the results table, which collapses to the list layout below `md`.
- No layout shift as lanes and results stream in: lanes reserve their height, and the table shows skeleton rows sized to the final rows.

## Design review notes
This is a check of the plan against generic defaults.
- Navy surfaces define the dark theme. Neutral slate and white surfaces define the light theme and give actions and status colors space to stand out.
- The mono face is limited to Usenet data and never used for labels or metadata.
- There are no card grids, eyebrows, middle-dot meta strings or numbered markers.
- The first implementation is reviewed from screenshots at `sm` and `lg`, in both themes, before the UI milestone counts as done (milestones.md).

## M8 visual overhaul

Keep the existing radar logo and build the workspace around deep green and warm ivory surfaces. Give each screen one clear heading and align its main actions to the same responsive grid. Use stronger panel and table hierarchy for Search and History, a clearer connection and configuration hierarchy in Settings, and a dedicated action area in the send drawer. Capture the idle search, running or completed search, send drawer, History, and Settings at 320px and 1440px in both themes. Compare the matched fixture screenshots before and after. Keep the search-to-send workflow and keyboard, contrast, and reduced-motion checks working throughout the redesign.

**Settings → Downloads** contains the SABnzbd summary, defaults, and category visibility. Show checkboxes for live categories and keep unavailable saved choices visible to the operator until removed. Leave connections and credentials in the connection setup panel. In the Send drawer, describe a default fallback or an unavailable link category before submitting the form.

### M92 UI review

Keep Settings drafts across section and NNTP provider switches, and warn before leaving the page with unsaved edits. Confirm before locking setup with unsaved edits or replacing a provider draft with discovered SABnzbd details. Settings sections have shareable URLs and existing links to the abook.link connection still work. Open Settings from Headers at Direct search, or at Connections when the provider needs setup. Make the SABnzbd connection easy to reach from Downloads and let operators retry a temporary category load failure. Link engine diagnostics to their configuration, use the same Stop at first hit label across the UI, and include Shortcuts and archive schedule context in the settings finder.

Keep app navigation and search timing tracks clear of labels at intermediate and phone widths. The Search guide has one Start searching action. Refresh active History rows during a search. Archive progress counts skipped failures as processed and names them separately from saved coverage.

### M93 UI follow-up

History labels when the search ran as Searched. Below the result engine badges, show the UTC posting date or date range from the saved matches whenever an engine supplied a date.

Search again in History or on a results page repeats a saved job with its stored query metadata, including the optional archive password, while keeping private fields out of public job responses. Search completion and SABnzbd status updates continue independently. A reopened job attaches to its search stream before loading its confirmed sends by exact job ID. Search and History share a single-flight, bounded poller for SABnzbd status and back off repeated unknown statuses for older sends. Archive actions temporarily disable during an index status read. The coverage grid marks even a single saved or failed position in a bucket, and the archive live region announces phase and status changes without announcing each progress update. Header coverage refreshes when the page first observes an archive run finish, including a run that began between polls. Archive controls indicate which group has the active run and prevent conflicting starts.

After an in-app restart, Settings refreshes the effective configuration and connection status. Include connection editor drafts when confirming a restart. Setup links open the relevant Connections controls and move focus there. Keep the Send drawer close action and form reachable even with long subjects on short viewports. Label the indexer availability estimate and show measured NNTP availability consistently across layouts. Place result export and catalogue pagination errors beside the action that triggered them.
