# Security

## Assets
- NNTP provider, Easynews and SABnzbd credentials.
- The ability to queue downloads on the user's SABnzbd.
- Search history, which reveals what the user looks for.

## Threats and mitigations
| Threat | Mitigation |
|---|---|
| Anyone who reaches the initial API can queue downloads | Limit direct access to a trusted LAN or use an authenticating reverse proxy. |
| Clients on the LAN can change Settings | Limit access to trusted clients. Deployments with managed config can mount the existing YAML read-only to disable Settings saves. |
| Forged trusted user headers | Trusted user headers affect send attribution only. A proxy issuing these headers strips client-supplied copies, sets the authenticated identity, and keeps the backend port private. |
| CSRF from another site triggering a send | No CORS. API mutations, including one-shot sends, check supplied `Origin` and `Sec-Fetch-Site` headers. The browser UI checks the original navigation before allowing auto-send. See api.md §Auth. |
| Secret leakage | Redact secret config fields. Scrub `password`, `p`, `link` and `apikey` query values from logs. Query-string responses use `Cache-Control: no-store`. Secrets go to third-party URLs only when their API requires it. Easynews uses an Authorization header. |
| Hostile HTML or XML from indexers | Scraped text is treated as data and rendered by Svelte as text, never `{@html}`. NZB parsing uses `encoding/xml`, which resolves no external entities, with responses capped at 64 MiB. HTML responses are capped at 8 MiB. |
| Outbound requests to unexpected hosts | Engine base URLs are fixed constants. User input only becomes query parameters, never hosts. |
| Container escape impact | `scratch`, non-root UID, `read_only`, and no shell. Recommended: `cap_drop: [ALL]` and `security_opt: [no-new-privileges:true]`. |

## Dependencies
- Dependabot covers Go modules, npm and the GitHub Actions in use.
- `govulncheck` runs in CI. `npm audit --omit=dev` runs in CI and fails on high-severity findings.
