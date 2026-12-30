# Configuration

## Model
- **Precedence,** lowest to highest:
  1. built-in defaults;
  2. YAML config file;
  3. environment variables;
  4. CLI flags (`--config`, `--listen`, `--log-level` only).
- **File location:** the `--config` flag, else `NZBSCOUT_CONFIG`, else `/config/config.yaml`.
  - On first `serve`, create the missing config file from the embedded example. Never copy environment values into YAML. Create the file with mode `0600`, and leave an existing file untouched. `config validate` and `config print` only read configuration.
  - A file that exists but can't be parsed is fatal.
- **Mounts:** mount the config directory at `/config` and application state at `/data`. Creating a missing config requires a writable directory. Settings can edit a file in a writable directory or an existing writable file bind-mounted directly into a Linux container. An existing read-only config keeps Settings locked. Supply credentials through env or `_FILE` where possible.
- **Secrets:** each secret value can come from a file instead, through `<VAR>_FILE`. The file's contents are trimmed. If both are set, `_FILE` wins.
- **Strict parsing:** validate YAML nodes against the config schema. Unknown and duplicate keys are fatal and reported with their line and column.
- **Semantic validation:**
  - Runs after merging.
  - Checks: URLs parse, ports are in range, durations parse, engine and provider names are unique and known, `directsearch.provider` exists, and `check.providers` exist.
  - All problems are reported together, then the process exits with code `2`.
- **Missing credentials:** they disable the dependent engine or provider, with a WARN and a `disabledReason`. That's fatal only if no engine is left enabled.
- **Reload:** a saved config change takes effect on restart. Settings and the config API distinguish active values from saved changes awaiting restart.
- **Implementation:** Cobra handles the CLI. Viper reads the environment overrides. The config loader validates YAML, applies named overrides and records each value's source.

## Connection setup

Set `NZBSCOUT_SERVER_SETUP_KEY` or `NZBSCOUT_SERVER_SETUP_KEY_FILE` in the deployment to enable the connection setup form. The setup key is managed through deployment configuration and is separate from the SABnzbd API key. The form uses the key for its current page session. With setup enabled, authenticated administrators can save the SABnzbd URL and API key, Easynews and NZBKing credentials, the abook.link developer key, and add or edit named NNTP providers. The setup response shows whether credentials are set and whether a replacement is pending. Credential values are write-only. Omit a credential to retain its saved value.

Environment, secret-file, flag and read-only settings keep precedence during setup. Settings shows their source and lock reason. All saved changes take effect after restart. Saved connection tests and server discovery use the effective SABnzbd settings that will apply after restart. Discovery returns connection details for a user-selected NNTP provider. The provider password is entered separately. Search and send through SABnzbd require only the SABnzbd connection. Direct search and completeness use nzb-scout's own NNTP connections. `server.base_url` is always managed through the deployment.

During setup, an administrator can check a selected SABnzbd address with a short unauthenticated version request and verify draft credentials before saving. The app honors deployment locks, stops at redirects, and requires a newly entered key before testing any destination different from the saved address. A setup save that changes the address must explicitly replace or clear an existing key.

A deployment-owned credential keeps its outbound destination locked during setup. Each supported field reports `envVar`, and secrets also report `envFileVar`. Settings shows these exact names and the YAML location beside fields the deployment manages.

Saving a new credential through setup restricts the saved YAML to its owner. Ordinary saves retain the existing file mode.

## NZBKing account

Save the account through authenticated Connection setup, or set `nzbking.username` and `nzbking.password` in YAML. Deployment equivalents are `NZBSCOUT_NZBKING_USERNAME` and `NZBSCOUT_NZBKING_PASSWORD`, with `_FILE` variants for both secrets. Also enable the `nzbking` engine; it remains disabled by default. Credential and enabled-state changes take effect after restart.

## abook.link catalogue

Save the key through authenticated Connection setup, or set `abook.api_key`, `NZBSCOUT_ABOOK_API_KEY`, or `NZBSCOUT_ABOOK_API_KEY_FILE` to enable [read-only catalogue search](abook-catalogue.md). The key takes effect after restart.

## Schema
[The example YAML](../internal/config/config.example.yaml) is committed, embedded, and printed by `nzb-scout config example`:
```yaml
server:
  listen: ":8080"
  base_url: ""                  # browser-facing URL for share links and Origin checks
  setup_key: ""                 # secret, configure through the deployment
  trusted_user_headers: [X-Authentik-Username, Remote-User, X-Forwarded-User]

data_dir: /data
header_archive_schedule: "off" # off|30m|nightly|weekly
header_archive_schedule_time: "00:00" # for nightly and weekly
header_archive_schedule_timezone: "UTC" # IANA name, e.g. America/Denver
header_archive_schedule_weekday: "sunday" # for weekly
header_index_auto_import: true  # import saved batches when an archive is configured

log:
  level: info                   # debug|info|warn|error
  format: json                  # json|text

download_client: sabnzbd        # sabnzbd|nzbget
nzbget:                         # see nzbget.md
  url: http://nzbget:6789
  username: ""                  # secret
  password: ""                  # secret
  category: ""
  visible_categories: []
  abook_category_mappings: []
  priority: -100
  timeout: 15s
sabnzbd:
  url: http://sabnzbd:8080
  api_key: ""                   # secret
  category: ""                  # "" = SAB default
  visible_categories: []       # empty = show every live category in the Send drawer
  abook_category_mappings: [] # optional list of board-slug=category mappings
  priority: -100
  timeout: 15s

easynews:                       # web search API
  username: ""
  password: ""                  # secret

nzbking:                        # HTML indexer account
  username: ""
  password: ""                  # secret

abook:
  api_key: ""                   # read-only abook.link developer key

providers:                      # NNTP: directsearch + completeness check
  - name: primary
    host: news.example.com
    port: 563
    tls: true
    username: ""
    password: ""                # secret
    connections: 20

engines:                        # list order within each search stage
  - { name: nzbindex,     enabled: true,  stage: first, timeout: 30s }
  - { name: binsearch,    enabled: true,  stage: first, timeout: 30s }
  - { name: nzbking,      enabled: false, stage: first, timeout: 30s }
  - { name: easynews,     enabled: true,  stage: next, timeout: 30s }
  - { name: directsearch, enabled: true,  stage: last, timeout: 10m,
      provider: primary, groups: [alt.binaries.mp3.abooks], hours_back: 12, hours_forward: 12,
      step: 20000, connections: 20, first_group_only: false }

search:
  concurrency: 4
  first_hit: true

check:
  sample_pct: 5
  sample_min: 50
  providers: [primary]

history:
  retention: 2160h              # 90 days
```

Expired history is pruned at startup and checked hourly while the server runs. Maintenance waits for in-flight searches, checks, and result actions. An unreferenced NZB cache file becomes eligible for cleanup after 24 hours.

## Search engine priority

In **Settings → Search & engines**, choose **Search first**, **Search next**, or **Search last** for each engine. Any number of engines may share a stage. Disabled engines retain their stage and are skipped. Save and restart to apply the new order.

The YAML field is `engines[].stage` and accepts `first`, `next`, or `last`. For example, use `NZBSCOUT_ENGINES_EASYNEWS_STAGE=first` to set Easynews through the deployment environment. Configurations that omit the field keep the defaults shown above.

The Direct search engine timeout applies to dated live scans. Undated local index searches can be cancelled while they run.

## Environment overrides
- **Scalars:** `NZBSCOUT_` + the YAML path, with `.` → `_` and upper-cased. Examples: `NZBSCOUT_SABNZBD_URL`, `NZBSCOUT_SABNZBD_API_KEY`, `NZBSCOUT_LOG_LEVEL`.
- **List items are addressed by `name`:**
  - providers: `NZBSCOUT_PROVIDERS_<NAME>_<FIELD>`, e.g. `NZBSCOUT_PROVIDERS_PRIMARY_PASSWORD`;
  - engines: `NZBSCOUT_ENGINES_<NAME>_<FIELD>`, e.g. `NZBSCOUT_ENGINES_NZBKING_ENABLED=true`.
  - Setting `NZBSCOUT_PROVIDERS_<NAME>_HOST` for a name not in the file creates that provider. Unset fields take the provider defaults (port 563, TLS on, 20 connections).
- **String lists:** comma-separated, e.g. `NZBSCOUT_CHECK_PROVIDERS=primary,backup`.
- **Direct search groups:** edit the Direct search engine's `groups` list or set `NZBSCOUT_ENGINES_DIRECTSEARCH_GROUPS` to a comma-separated list. Use up to 32 group names in priority order. The sole default is `alt.binaries.mp3.abooks`. An empty list means each direct search must specify its own groups.
- **Secret files:** add `_FILE` to a secret variable, e.g. `NZBSCOUT_SABNZBD_API_KEY_FILE=/run/secrets/sab_api_key`, `NZBSCOUT_NZBGET_PASSWORD_FILE=/run/secrets/nzbget_password`.
- **Unknown variables:** an `NZBSCOUT_*` variable that matches no field is a validation error, which catches typos.

## Settings API

- `GET /api/v1/config` returns each field's effective `value`, `source` (`default`, `file`, `env`, `env-file` or `flag`), and `editable` status. Fields overridden by env, `_FILE` or flags are locked. List fields use the same names and per-field overrides as env configuration.
- The response contains a `fields` map keyed by dotted paths such as `server.listen` and `engines.easynews.enabled`, plus `restartRequired`. A field may report `pending` and a lock `reason`.
- `PATCH /api/v1/config` accepts a partial YAML-shaped JSON object. Named list items are addressed by name, and only fields supplied in the patch change. Reject unknown, locked or secret fields and validate the merged configuration before writing. A rejected edit leaves the file untouched.
- Save changes atomically in the config directory. A directly mounted file keeps its inode and is written in place after validating the complete candidate and rechecking the current file under an advisory file lock. Attempt to restore the original content after a failed in-place write. External tools must cooperate with the advisory lock to serialize writes. Use a directory mount when external readers need to see only complete writes. The response includes the active values and saved values awaiting restart. A read-only file keeps all fields locked.
- Secret fields report their source and whether they are set. Edit credentials through the deployment environment or the managed config file. The API accepts edits to non-secret fields.
- Manage outbound destinations (`sabnzbd.url`, `nzbget.url` and provider hosts, ports, and TLS), `server.listen`, `server.base_url`, trusted user headers, and `data_dir` through YAML or the deployment environment. Lock these fields in the Settings API because they control credential destinations, the HTTP trust boundary, and filesystem access.

## Secrets and redaction
- Secret fields carry a `secret:"true"` struct tag.
- `config print` masks secrets as `***`. Logs and API responses exclude the actual values.
- `config print` marks each value's source with a comment: `# default`, `# file`, `# env`, `# env-file` or `# flag`.

## CLI
`scratch` has no shell, so every operational need is a subcommand of the one binary.

| Command | Purpose | Exit |
|---|---|---|
| `nzb-scout [serve]` | Run the server | |
| `nzb-scout healthcheck [--url http://127.0.0.1:8080/healthz]` | Used by `HEALTHCHECK` | 0 healthy, 1 not |
| `nzb-scout config validate` | Load and validate, listing every problem | 0 ok, 2 invalid |
| `nzb-scout config print` | Effective config as YAML, redacted, with source comments | 0 / 2 |
| `nzb-scout config example` | Print the embedded `config.example.yaml` | 0 |
| `nzb-scout version` | Version, commit, build date (ldflags) | 0 |

## Header archive schedule

`header_archive_schedule` accepts `off` (default), `30m`, `nightly`, or `weekly`. Nightly and weekly use `header_archive_schedule_time` in 24-hour `HH:MM` format (default `00:00`) and `header_archive_schedule_timezone` as an IANA time zone such as `America/Denver` (default `UTC`). Weekly uses `header_archive_schedule_weekday` as a lowercase weekday name (default `sunday`). Set these in **Settings → Direct search**, in YAML, or with the corresponding `NZBSCOUT_HEADER_ARCHIVE_SCHEDULE`, `NZBSCOUT_HEADER_ARCHIVE_SCHEDULE_TIME`, `NZBSCOUT_HEADER_ARCHIVE_SCHEDULE_TIMEZONE`, and `NZBSCOUT_HEADER_ARCHIVE_SCHEDULE_WEEKDAY` variables. The schedule uses the active Direct search groups and provider after restart. It needs the header archive mount and at least one saved batch per group. [Scheduling behavior](header-archive-pilot.md#scheduled-catch-up)

**Restart from the UI:** `POST /api/v1/server/restart` asks the process to shut down cleanly so a container restart policy (`restart: unless-stopped` or equivalent) brings it back with the saved configuration active. The endpoint is a mutation under the same-origin checks. While an archive run is active it returns `409` with the run state unless the request carries `{"confirm":true}`, in which case the run is cancelled first and the shutdown proceeds. The response is sent before exit; clients should poll a health or status endpoint until the service returns. Deployments without a restart policy leave the service stopped after the exit — the UI warns that the deployment must run under a restart policy. The Settings **Advanced** section shows a **Restart server** action whenever `restartRequired` is true or on demand, explains that in-flight work is cancelled, and polls until the service is back, then reloads configuration and connection status so pending values show as active. Save or discard drafts in Settings and Connection setup before confirming a restart.

A configured archive imports into SQLite automatically. Set `header_index_auto_import: false` in YAML or `NZBSCOUT_HEADER_INDEX_AUTO_IMPORT=false` to opt out after restart. [Automatic SQLite import](header-index-pilot.md#automatic-import)

Set `sabnzbd.visible_categories` in **Settings → Downloads**, in YAML, or with the comma-separated `NZBSCOUT_SABNZBD_VISIBLE_CATEGORIES` environment variable. The setting applies after restart and only changes which explicit choices appear in the Send drawer. Choose **Edit connection in Connections** from Downloads to set the SABnzbd connection.

Set `sabnzbd.abook_category_mappings` in Downloads, in YAML as a list of `board-slug=category` strings, or with the comma-separated `NZBSCOUT_SABNZBD_ABOOK_CATEGORY_MAPPINGS` environment variable. Each board slug can appear once. An empty list keeps the standard category defaults. Saved board mapping changes apply immediately. Other settings retain their restart behavior.
