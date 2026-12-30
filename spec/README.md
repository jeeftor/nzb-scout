# nzb-scout specification (v0.9)

These files are the source of truth for nzb-scout. Change the spec first, then the code. A code change that contradicts the spec is a bug in one or the other, and the fix starts here.

| Document | Covers |
|---|---|
| [overview.md](overview.md) | Purpose, goals, non-goals, glossary |
| [architecture.md](architecture.md) | Components, repository layout, domain model, persistence |
| [header-index-pilot.md](header-index-pilot.md) | Import archived headers into a local SQLite index, preview matches, and build NZBs from Direct search |
| [header-archive-pilot.md](header-archive-pilot.md) | Opt-in NNTP header downloads and NAS storage |
| [engines.md](engines.md) | Search engines, NZBLNK, orchestration, NZB handling, completeness check |
| [prowlarr.md](prowlarr.md) | Sync Usenet indexers from Prowlarr as search engines |
| [sabnzbd.md](sabnzbd.md) | Handoff to SABnzbd |
| [api.md](api.md) | Query-string entry points, REST, SSE, auth |
| [mcp.md](mcp.md) | Read-only MCP server at `/mcp` for chat clients and automation |
| [abook-catalogue.md](abook-catalogue.md) | Optional abook.link catalogue search and browser handoff |
| [config.md](config.md) | Config file, env overrides, secrets, CLI |
| [container.md](container.md) | Scratch image, runtime contract, example deployment |
| [ui.md](ui.md) | Visual design: tokens, typography, layout, screens, components, motion, copy |
| [onboarding.md](onboarding.md) | First-visit Search guide and optional connection setup |
| [security.md](security.md) | Threat model and mitigations |
| [integration.md](integration.md) | Synthetic connection setup, Direct search, download, and screenshots |
| [testing.md](testing.md) | Test strategy by layer |
| [release.md](release.md) | CI, image publishing, versioning |
| [milestones.md](milestones.md) | Build order and acceptance criteria |
| [decisions.md](decisions.md) | Decision log |

## Conventions
- **Requirement words:** "must" means required for v1, "should" means expected unless there's a recorded reason not to, and "may" means optional.
- **Placeholders:** examples use `nzb.example.net` for the app and `sabnzbd:8080` for SABnzbd. Real deployment values never go in this repo.
- **Versioning:** the spec version goes up when a milestone's scope changes. Small fixes and clarifications don't change it.
