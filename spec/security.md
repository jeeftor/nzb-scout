# Security

## Assets
- NNTP provider, Easynews, NZBKing and SABnzbd credentials, plus authenticated indexer session cookies.
- The ability to queue downloads on the user's SABnzbd.
- Search history, which reveals what the user looks for.

## Threats and mitigations
| Threat | Mitigation |
|---|---|
| Anyone who reaches the API can access history and queue downloads | Bind to loopback or a trusted LAN. For access beyond that network, authenticate both the UI and API at an HTTPS reverse proxy and keep the container port private. |
| Clients on the LAN can change Settings | Limit access to trusted clients. Deployments with managed config can mount the existing YAML read-only to disable Settings saves. |
| Connection setup can change credential destinations | Enable setup with a deployment-managed secret key. Require this key for setup views, writes, tests and discovery. Keep the authenticated key in page memory and apply the same-origin check to setup requests. Omit all credential values from responses and logs. |
| Forged trusted user headers | Trusted user headers affect send attribution only. A proxy issuing these headers strips client-supplied copies, sets the authenticated identity, and keeps the backend port private. |
| Clickjacking the UI inside a hostile frame | `Content-Security-Policy: frame-ancestors 'self' https://abook.link` on UI responses limits embedding to the app itself and the abook.link forum integration. The embedded layout requires the explicit `embed=1` entry point, keeps every mutation behind the existing Origin and Sec-Fetch-Site checks, and exposes nothing to the embedding page beyond the documented postMessage status bridge. |
| CSRF from another site triggering a send | No CORS. API mutations, including one-shot sends, check supplied `Origin` and `Sec-Fetch-Site` headers. The browser UI checks the original navigation before allowing auto-send. See api.md §Auth. |
| Credential leakage | Keep SABnzbd API keys, indexer credentials, session cookies and provider credentials out of logs, API responses, history and exported NZBs. Scrub `apikey` query values. Easynews uses an Authorization header. NZBKing credentials are submitted only as form fields to its fixed HTTPS sign-in endpoint; the resulting cookie jar stays in memory. |
| Accidental sharing of archive passwords | Archive passwords are post data. They can be saved with the job and included in NZB metadata. A password-bearing filename requires an explicit export. Omit archive passwords from job, event, and ordinary send responses, including the job embedded in history. As an explicit operator-facing exception, the history endpoint exposes the password recorded on each confirmed send; no other API surface does. Scrub `password`, `p` and `link` query values from logs. Query-string entry points and NZB exports use `Cache-Control: no-store`. |
| Hostile HTML or XML from indexers | Scraped text is treated as data and rendered by Svelte as text, never `{@html}`. NZB parsing uses `encoding/xml`, which resolves no external entities, with responses capped at 64 MiB. HTML responses are capped at 8 MiB. |
| Outbound requests to unexpected hosts | Engine base URLs are fixed constants. User input only becomes query parameters, never hosts. |
| Container escape impact | `scratch`, non-root UID, `read_only`, and no shell. Recommended: `cap_drop: [ALL]` and `security_opt: [no-new-privileges:true]`. |

## Dependencies
- CI runs `npm audit --omit=dev` and fails on high-severity findings in production web dependencies.
- CI uses `govulncheck` on the Linux amd64 and arm64 binaries extracted from the Docker build. A vulnerability finding in either binary stops publication.
- Dependabot opens weekly update pull requests for Go modules, npm packages, GitHub Actions, and Docker base images. Repository security updates remain enabled for newly disclosed vulnerabilities. `modernc.org/sqlite` and its supporting `modernc.org` modules are grouped in one update pull request; sqlite and libc must still move as the exact pair required by the sqlite module, so that pull request needs manual review rather than automatic merging.
