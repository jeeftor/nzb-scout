# Container image and deployment

## Image
A multi-stage `Dockerfile`:
1. **web:** `node:22-alpine` runs `npm ci`, generates the OpenAPI types, and builds the frontend, producing `web/dist`.
2. **build:** the patched Go Alpine image pinned in the [Dockerfile](../Dockerfile) cross-compiles the static binary and collects the runtime license notices.
   - The binary imports `time/tzdata`, so `TZ` works without zoneinfo files.
3. **final:** `FROM scratch` with:
   - `/nzb-scout` (the binary)
   - `/LICENSE`, `/NOTICE`, and dependency notices under `/licenses`
   - `/etc/ssl/certs/ca-certificates.crt`, copied from the build stage
   - `USER 65532:65532`
   - `WORKDIR /data`, `VOLUME ["/config", "/data"]`, `EXPOSE 8080`
   - `ENTRYPOINT ["/nzb-scout"]`, `CMD ["serve"]`
   - `HEALTHCHECK --interval=30s --timeout=3s CMD ["/nzb-scout","healthcheck"]`
   - OCI labels (`org.opencontainers.image.source`, `.version`, `.revision`, `.licenses=MIT`)

**Targets:** `linux/amd64` and `linux/arm64`. The uncompressed regular-file payload of the final root filesystem — the sum of regular-file sizes, not Docker's storage-backend-dependent `.Size` — is under 25,000,000 bytes for each architecture.

## Runtime contract
- **Writes:** state goes to `data_dir` (default `/data`). Config creation and edits write to the config directory (default `/config`). NZBs and uploads are handled in memory. The root filesystem supports `read_only: true`.
- **Startup:** the app creates a missing config file, `<data_dir>/nzb/` and the database. If a required write fails due to permissions, it exits `1` with a message naming the path, UID/GID and how to fix it. For an existing config file, both writable directory binds and writable single-file binds support Settings. A read-only config keeps Settings locked.
- **User:** runs fine under any UID/GID given by `user:`. The app looks up no user database.
- **Shutdown:** on SIGTERM, it stops accepting connections, cancels running jobs (marking them `cancelled`), lets in-flight sends finish for up to 10 s, then exits `0`.
- **Logs:** go to stdout as JSON (slog), one line per request at `debug`. Startup reports the build, enabled engines and configuration state without credentials, including exact settings for a missing SABnzbd key. Every send is logged at `info`, with the user, name and category.

## Default deployment (`compose.yaml`)

The default Compose file starts public indexer search and NZB export with no credentials, publishes a loopback port, and persists configuration and search history in named volumes. Optionally add `compose.setup.yaml` to mount a separate setup key from `secrets/setup_key` and enable connection setup in Settings. Keep the secret directory mode `0700` and the mounted file mode `0444` for the container user. Existing deployments may continue using the SABnzbd example.

## Deployment with environment-managed SABnzbd (`compose.example.yaml`)
```yaml
services:
  nzb-scout:
    image: ${NZBSCOUT_IMAGE:-ghcr.io/jeeftor/nzb-scout:latest}
    read_only: true
    environment:
      TZ: Etc/UTC
      NZBSCOUT_SABNZBD_URL: ${SABNZBD_URL:?Set SABNZBD_URL to your SABnzbd server URL}
      NZBSCOUT_SABNZBD_API_KEY_FILE: /run/secrets/sab_api_key
      NZBSCOUT_EASYNEWS_USERNAME: ${EASYNEWS_USER:-}
      NZBSCOUT_EASYNEWS_PASSWORD: ${EASYNEWS_PASS:-}
      NZBSCOUT_PROVIDERS_PRIMARY_HOST: ${NNTP_HOST:-news.example.com}
      NZBSCOUT_PROVIDERS_PRIMARY_USERNAME: ${NNTP_USER:-}
      NZBSCOUT_PROVIDERS_PRIMARY_PASSWORD: ${NNTP_PASS:-}
    volumes:
      - config:/config
      - data:/data
    secrets: [sab_api_key]
    ports: ["127.0.0.1:8080:8080"]             # bind to a trusted LAN interface for LAN clients
    restart: unless-stopped
secrets:
  sab_api_key:
    file: ./secrets/sab_api_key
volumes:
  config:
  data:
```

The named volumes inherit ownership for the image's default UID and GID. The app creates `/config/config.yaml` on first start. For deployed acceptance, set `NZBSCOUT_IMAGE` to the published candidate version or its image digest from the GitHub release. Deployments that replace the volumes with bind mounts must make the host paths writable by their configured container UID and GID.

Put the SABnzbd API key in `secrets/sab_api_key`. Keep `secrets/` mode `0700` on the host and the file mode `0444` so Docker's non-root container user can read the single mounted file. Set `SABNZBD_URL` to an address reachable from the container.

## Reverse proxy
- **Placement:** for proxy deployments, keep the app port private. Authenticate the entire origin, including `/api/v1`, `/mcp`, and the userscript route. The proxy can set a trusted user header for send attribution.
- **SSE:** proxies must not buffer `/api/v1/jobs/*/events`. The app sends `X-Accel-Buffering: no` and `Cache-Control: no-cache`.
- **LAN access:** the Compose example binds to loopback. For direct LAN access, bind to the host's trusted LAN address and restrict access to that network. The initial API requires no credentials. See api.md §Auth.

Deployment details for a particular environment (hostnames, proxy config, secrets) belong in that environment's own repository, not here.
