# SABnzbd handoff

The send and category calls are ported from nzb-monkey-go's [`target_sabnzbd.go`](https://github.com/Tensai75/nzb-monkey-go/blob/main/target_sabnzbd.go) (MIT). It lives in `package main` and depends on that tool's global config, so it's ported rather than imported. nzb-scout adds the startup probe, status polling and structured errors on top.

All calls go to `{sabnzbd.url}/api` with `output=json&apikey=…`.

| Purpose | Call |
|---|---|
| Startup probe | `mode=version`. On failure, log a clear error and report `/readyz` as not ready. The app still serves. |
| Categories | `mode=get_cats`, cached for 5 minutes |
| Send | multipart `POST mode=addfile&nzbname=<name>&password=<pw>&cat=<cat>&priority=<p>`, with the NZB in file field `name` |
| Status | `mode=queue&nzo_ids=<id>`; if the job isn't in the queue, `mode=history&nzo_ids=<id>` |

- **Send success:** `status: true` and a non-empty `nzo_ids`. Anything else is an error, and SAB's own message is passed through.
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
- **Host whitelist:** SABnzbd rejects requests whose `Host` isn't in its `host_whitelist`. If the container hostname is refused, either add it to the whitelist or point `sabnzbd.url` at an address SAB accepts. The startup probe error must say this.
