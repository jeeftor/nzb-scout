# SABnzbd handoff

The send and category calls are ported from nzb-monkey-go's [`target_sabnzbd.go`](https://github.com/Tensai75/nzb-monkey-go/blob/main/target_sabnzbd.go) (MIT). It lives in `package main` and depends on that tool's global config, so it's ported rather than imported. nzb-scout adds connection checks, status polling and structured errors.

All calls go to `{sabnzbd.url}/api` with `output=json`. Calls that require the key also send `apikey=…`.

| Purpose | Call |
|---|---|
| Address check | `mode=version`, without credentials, when a setup administrator checks the selected address. |
| Optional service health | `mode=get_cats` verifies the active key when `/api/v1/sab/health` is requested. |
| Categories | `mode=get_cats`, cached for 5 minutes |
| Send | multipart `POST mode=addfile&nzbname=<name>&password=<pw>&cat=<cat>&priority=<p>`, with the NZB in file field `name` |
| Status | `mode=queue&nzo_ids=<id>`; if the job isn't in the queue, `mode=history&nzo_ids=<id>` |

- **Send success:** `status: true` and a non-empty `nzo_ids`. Preserve the first returned ID for this single-file upload. A definite rejection returns an error. A lost response after sending, an upstream 5xx, or an unreadable success response leaves acceptance unknown. Never retry an uncertain upload automatically. Redact keys and passwords from upstream errors.
- **Receipt storage:** After an upload, retry only the local receipt write using the original receipt ID. If the receipt cannot be saved, show an unknown outcome and ask the user to check the SABnzbd queue before sending again. Upload diagnostics identify the result and SABnzbd queue ID.
- **Priority:**
  - `-100`: SAB default
  - `-2`: paused (also set by `paused: true`)
  - `-1`: low
  - `0`: normal
  - `1`: high
  - `2`: force
- **Status mapping:**
  - queue `Queued` → `queued`; `Downloading`, `Fetching` or `Grabbing` → `downloading`; `Paused` → `paused`
  - history `Completed` → `completed`; `Failed` → `failed`
  - otherwise `unknown`
- **Name:** defaults to the Query title, else the header. Characters that are invalid in filenames are replaced.
- **Archive password:** optional. Prefer the password supplied with the send, then the password supplied with the search, then any password read from the source NZB. Send the selected value through SABnzbd's `password` field. Omit that field if no password is available. The automatic upload uses the plain filename and job name. Users can explicitly export a `Title {{password}}.nzb` filename for manual upload or sharing.
- **Host whitelist:** SABnzbd can refuse requests for a hostname outside its `host_whitelist`. The setup address check explains how to use a hostname SABnzbd accepts.

## Visible categories

**Settings → Downloads** shows the connection status and SABnzbd defaults. **Visible categories** saves exact SABnzbd category names as `sabnzbd.visible_categories`. An empty list shows all available categories. The Send drawer uses the intersection of the saved list and SABnzbd’s reported names. The built-in `*` category is represented by the default choice. While a limit is active, a category from a link must be in the offered options to prefill the drawer. Otherwise explain why the prefill could not be applied.

**abook.link board mappings** associate an exact forum board slug with a SABnzbd category. A saved mapping takes effect immediately. The Send drawer uses a mapping when the saved search includes that board and SABnzbd lists the mapped category in the drawer. An explicit category on the search link takes precedence. If the mapping cannot be applied, the drawer keeps its existing default behavior. Board mappings affect the drawer and still require confirmation. When a saved search includes a board, the drawer shows its abook.link board link and refreshes its saved category on open. A refreshed mapping can preselect an untouched category. A category selected in the drawer or supplied explicitly by the search link takes precedence. If the operator can edit mappings and has chosen a different live, visible category, the drawer offers an unchecked option to remember it for that board. Save that board rule before submitting the send. If saving fails, leave the drawer open and let the operator retry or uncheck the option and send without saving.

The drawer labels the app’s configured default when it is available within the current options. If the visibility list hides that category or SABnzbd does not report it, label the fallback **SABnzbd default** and request SABnzbd's own default explicitly. A failed category lookup uses the same fallback while a limit is active. An explicit wildcard in a link uses SABnzbd’s wildcard behavior. This is a presentation setting for interactive sends. Direct API sends, automatic sends, and connection diagnostics still use their existing semantics.
