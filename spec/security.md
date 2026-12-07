# Security

## Assets
- NNTP provider, Easynews and SABnzbd credentials.
- The ability to queue downloads on the user's SABnzbd.
- Search history, which reveals what the user looks for.

## Threats and mitigations
| Threat | Mitigation |
|---|---|
| Anyone who reaches the port can queue downloads | A reverse proxy with forward-auth is the expected deployment. With `server.api_key`, direct callers must authenticate. Docs warn against exposing the port (api.md §Auth). |
| Forged trusted user headers from a client that bypasses the proxy | The trusted headers are only used to record who did something, never for authorization beyond the api_key check. The docs require that the port be reachable only through the proxy. |
| CSRF from another site triggering sends via the user's authenticated session | No CORS. State-changing endpoints check `Origin` against `base_url`. GET entry points with `send=1` need either an API key or a same-origin `Sec-Fetch-Site`; otherwise `send` is ignored and the UI asks for confirmation. |
| Secret leakage | Redaction by struct tag (config.md). Secrets are never put in URLs to third parties except where the upstream API requires it. Easynews uses an Authorization header. Logs scrub `apikey=` query params. |
| Hostile HTML or XML from indexers | Scraped text is treated as data and rendered by Svelte as text, never `{@html}`. NZB parsing uses `encoding/xml`, which resolves no external entities, with responses capped at 64 MiB. HTML responses are capped at 8 MiB. |
| Outbound requests to unexpected hosts | Engine base URLs are fixed constants. User input only becomes query parameters, never hosts. |
| Container escape impact | `scratch`, non-root UID, `read_only`, and no shell. Recommended: `cap_drop: [ALL]` and `security_opt: [no-new-privileges:true]`. |

## Dependencies
- Dependabot covers Go modules, npm and the GitHub Actions in use.
- `govulncheck` runs in CI. `npm audit --omit=dev` runs in CI and fails on high-severity findings.
