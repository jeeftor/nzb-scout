# First-run onboarding

**Status** — First-visit guide in M57. Optional setup checklist in M95.

## Goal

A user can start nzb-scout with empty config and data volumes, open the web app, and search NZBIndex and BinSearch without supplying credentials or completing a setup checklist. If an indexer returns a result with a usable NZB, the user can download it from the result row. Users who want to send NZBs, search Easynews or NZBKing, or use their own Usenet provider can configure those features when they need them.

The default deployment creates its configuration at startup. The guide connects users to the existing Settings screens for testing and saving connections. See the [quick start](../README.md#quick-start), [connection setup contract](config.md#connection-setup), and [security model](security.md).

## First visit

Show a compact **Get started** panel on the plain Search page. **Add a connection** opens the optional checklist on the existing getting-started route. Keep the search form usable on that page from the start. Use a non-modal panel so existing deployments and shared browsers can still start a search immediately.

| Action | What happens |
|---|---|
| **Start searching** | Close the panel for this browser and focus the search field. The panel explains that the field accepts a Usenet header or NZBLNK. |
| **Add a connection** | Open the optional checklist at `/getting-started`. Use **Start searching** to close the guide and focus the Search field. |

Use a browser-local dismissal flag. A browser with no flag can show the panel regardless of install age. Keep **Getting started** available from Settings, including after dismissal. That link opens `/getting-started`, which reopens the guide on Search in any browser. The existing `/search?getting-started=1` link opens the same checklist. If browser storage is unavailable, dismissal still works for the current page. Opening a search link, NZBLNK, job, or history entry takes the user straight to its destination with its existing behavior.

Show only effectively enabled engines. Label the list **Public search engines** if every listed engine is public and **Enabled search engines** otherwise. Keep enabled and reachable as separate states. If a search engine request fails, show the engine-specific failure alongside any results from the other engine. A completed search with zero matches gets its own outcome.

## Optional setup

The checklist explains what each connection unlocks and links to the existing Settings controls. Tasks are independent and appear in this order.

| Task | Value to the user | Where setup happens |
|---|---|---|
| **Send to SABnzbd** | Queue an NZB directly. Export remains available from Search. | Open SABnzbd connection setup. Reuse its address check and API-key test. |
| **Search Easynews** | Add the user's Easynews account as a search source. | Open Easynews connection setup. Link to the engine test once the saved credentials are active. |
| **Search NZBKing** | Add the user's NZBKing account as a search source. | Open NZBKing connection setup. Link to the engine test once the saved credentials are active. |
| **Connect a Usenet provider** | Enable article availability checks and configure groups for Direct search. Searches without a post date use indexed headers. | Open NNTP provider setup. From there, link to the settings for choosing provider and groups. |
| **Archive headers** | Save headers for local indexing. | Link to the header archive setup guide and Headers. The deployment operator supplies the archive mount and path. |

Only fetch the provider list and archive inventory for the guide when the checklist is open. Keep Search usable while status loads or when status reads fail. Only show tasks that need attention in the main checklist. Keep configured services visible in a short summary. Use positive capability labels such as **Send to SABnzbd** and **Check article availability** so users can choose based on what they want to do.

For each task, show the state the app can establish:

- **Configured** when the effective settings are sufficient to try the feature. Offer **Test connection** where the app has a test. Show its result separately.
- **Restart required** when saved values differ from active values. Explain which action becomes available after restart and keep a route back to Search.
- **Setup key required** when the task can be continued through authenticated Connection setup. The link focuses the unlock field and opens the matching setup form after unlock.
- **Managed by deployment** when an environment override, secret file, read-only configuration, or missing setup key prevents editing. Link to the specific configuration instructions and show the applicable field names.

Derive setup ownership and restart state from the required fields for each task. A server-wide restart flag does not establish which task changed. A configured setup key does not establish that this browser can edit a connection. The public settings view only exposes pending values for non-secret fields. Show a shared restart note and link to Settings when the public view cannot identify any affected service, or when another connection still asks for a setup key. That connection may have saved credentials awaiting restart. When Settings recovers from a failed configuration read, restore focus to the linked setup control. Opening the checklist reuses the Search page’s active capability, engine and configuration reads. Tests or discovery requests run after explicit user action. The wizard retains the existing deployment-managed setup key and connection permissions. Credential values stay within the existing setup forms and out of wizard state. Completing, reopening, or dismissing onboarding leaves saved settings alone.

## Acceptance

| Scenario | Expected behavior |
|---|---|
| Fresh default container with empty volumes and no setup key | Open Search, dismiss or skip the guide, submit a known fixture header, and download its NZB. The path has zero setup steps. |
| One public indexer errors and the other returns a match | Show the result and a usable download action. The engine detail explains the failed source. |
| Both public indexers return no matches | Show a clear no-results state. Search and edit remain available. |
| Existing deployment has services configured through environment variables | Reflect their effective state. Connection edits remain locked with the applicable configuration source visible. |
| Setup is enabled and an operator saves a connection | Use the existing test and save flow. Show pending restart until the service reloads the settings. |
| Setup is disabled or config is read-only | Explain how the operator can configure the service. Search continues to work from the same screen. |
| Open a search or NZBLNK link in a browser that has yet to dismiss the guide | Preserve prefilling, auto-search behavior, and any send review step. |
| Revisit in the same browser or reopen from Settings | Honor dismissal on Search. Show the current service states when reopened. |

Use browser fixtures for deterministic search and NZB download acceptance. Separately smoke-test an empty-volume container and make one live public-indexer search on the supported deployment. Verify keyboard dismissal, focus after **Start searching**, and layout at narrow widths in both themes.
