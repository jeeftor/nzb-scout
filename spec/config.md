# Configuration

## Model
- **Precedence,** lowest to highest:
  1. built-in defaults;
  2. YAML config file;
  3. environment variables;
  4. CLI flags (`--config`, `--listen`, `--log-level` only).
- **File location:** the `--config` flag, else `NZBSCOUT_CONFIG`, else `/config/config.yaml`.
  - A missing file is fine: the app logs one INFO line and runs on defaults plus env, so env-only deploys work.
  - A file that exists but can't be parsed is fatal.
- **Mounts:** config is read-only at `/config`, and mutable state lives in `/data`. The config file should hold no secrets, so it can be committed or templated.
- **Secrets:** each secret value can come from a file instead, through `<VAR>_FILE`. The file's contents are trimmed. If both are set, `_FILE` wins.
- **Strict parsing:** `yaml.v3` with `KnownFields(true)`. An unknown key is fatal, and the error gives the line and column.
- **Semantic validation:**
  - Runs after merging.
  - Checks: URLs parse, ports are in range, durations parse, engine and provider names are unique and known, `directsearch.provider` exists, and `check.providers` exist.
  - All problems are reported together, then the process exits with code `2`.
- **Missing credentials:** they disable the dependent engine or provider, with a WARN and a `disabledReason`. That's fatal only if no engine is left enabled.
- **Reload:** not supported in v1. A config change means a restart.
- **Implementation:** hand-written. Load defaults, decode the file over them, then apply the env overlay by walking struct tags. No viper or koanf.

## Schema
`config.example.yaml` is committed, embedded, and printed by `nzb-scout config example`:
```yaml
server:
  listen: ":8080"
  base_url: ""                  # public URL, e.g. https://nzb.example.net (share links, Origin check)
  api_key: ""                   # secret; see api.md §Auth
  trusted_user_headers: [X-Authentik-Username, Remote-User, X-Forwarded-User]

data_dir: /data

log:
  level: info                   # debug|info|warn|error
  format: json                  # json|text

sabnzbd:
  url: http://sabnzbd:8080
  api_key: ""                   # secret
  category: ""                  # "" = SAB default
  priority: -100
  timeout: 15s

easynews:                       # web search API
  username: ""
  password: ""                  # secret

providers:                      # NNTP: directsearch + completeness check
  - name: primary
    host: news.example.com
    port: 563
    tls: true
    username: ""
    password: ""                # secret
    connections: 20

engines:                        # list order = priority
  - { name: easynews,     enabled: true,  timeout: 30s }
  - { name: nzbindex,     enabled: true,  timeout: 30s }
  - { name: binsearch,    enabled: true,  timeout: 30s }
  - { name: directsearch, enabled: true,  timeout: 10m,
      provider: primary, hours_back: 12, hours_forward: 12,
      step: 20000, connections: 20, first_group_only: false }
  - { name: nzbking,      enabled: false, timeout: 30s }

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

## Environment overrides
- **Scalars:** `NZBSCOUT_` + the YAML path, with `.` → `_` and upper-cased. Examples: `NZBSCOUT_SABNZBD_URL`, `NZBSCOUT_SABNZBD_API_KEY`, `NZBSCOUT_LOG_LEVEL`.
- **List items are addressed by `name`:**
  - providers: `NZBSCOUT_PROVIDERS_<NAME>_<FIELD>`, e.g. `NZBSCOUT_PROVIDERS_PRIMARY_PASSWORD`;
  - engines: `NZBSCOUT_ENGINES_<NAME>_<FIELD>`, e.g. `NZBSCOUT_ENGINES_NZBKING_ENABLED=true`.
  - Setting `NZBSCOUT_PROVIDERS_<NAME>_HOST` for a name not in the file creates that provider. Unset fields take the provider defaults (port 563, TLS on, 20 connections).
- **String lists:** comma-separated, e.g. `NZBSCOUT_CHECK_PROVIDERS=primary,backup`.
- **Secret files:** any variable plus `_FILE`, e.g. `NZBSCOUT_SABNZBD_API_KEY_FILE=/run/secrets/sab_api_key`.
- **Unknown variables:** an `NZBSCOUT_*` variable that matches no field is a validation error, which catches typos.

## Secrets and redaction
- Secret fields carry a `secret:"true"` struct tag.
- They show as `***` in `config print`, in logs, and in every API response. The values are never serialized.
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
