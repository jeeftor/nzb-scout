# Security policy

## Reporting a vulnerability

Do not open a public issue with exploit details, credentials, private URLs, search history, or user data.

Check the repository's **Security** tab for **Report a vulnerability** and use that private form when it is available. If the private-reporting form is unavailable, open a public issue containing only a request for a private contact path — for example, “Security report: please provide a private contact path” — and omit all vulnerability details. The maintainer can then arrange a private channel.

Include the nzb-scout version or commit, operating system and architecture, deployment method, impact, and reproduction steps when reporting through the private channel. Redact account passwords, API keys, setup keys, private URLs, and unrelated search or release details.

## Supported versions

Security fixes are developed on `master` and published in the newest release line. Run the newest available patch release. The project does not maintain multiple simultaneous release branches.

## Deployment boundary

nzb-scout intentionally has no built-in sign-in. The supported deployment boundary is loopback, a trusted LAN, or an authenticating HTTPS reverse proxy that protects the entire origin, including `/api/v1`, `/mcp`, and the userscript route. Issues that arise from publishing the port outside that boundary are deployment exposure rather than application vulnerabilities, but please report unclear or incorrect documentation.

See [spec/security.md](spec/security.md) for the threat model and dependency-scanning controls.
