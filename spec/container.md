# Container image and deployment

## Image
A multi-stage `Dockerfile`:
1. **web:** `node:22-alpine` runs `npm ci && npm run build`, producing `web/dist`.
2. **build:** `golang:1.25-alpine` runs `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X …version/commit/date"`.
   - The binary imports `time/tzdata`, so `TZ` works without zoneinfo files.
3. **final:** `FROM scratch` with:
   - `/nzb-scout` (the binary)
   - `/etc/ssl/certs/ca-certificates.crt`, copied from the build stage
   - `USER 65532:65532`
   - `WORKDIR /data`, `VOLUME ["/data"]`, `EXPOSE 8080`
   - `ENTRYPOINT ["/nzb-scout"]`, `CMD ["serve"]`
   - `HEALTHCHECK --interval=30s --timeout=3s CMD ["/nzb-scout","healthcheck"]`
   - OCI labels (`org.opencontainers.image.source`, `.version`, `.revision`, `.licenses=MIT`)

**Targets:** `linux/amd64` and `linux/arm64`, with the image under 25 MB.

## Runtime contract
- **Writes:** only to `data_dir` (default `/data`). Nothing else is written, and there's no temp dir; NZBs and uploads are handled in memory. So `read_only: true` must work.
- **Startup:** the app creates `<data_dir>/nzb/` and the database. If `/data` isn't writable, it exits `1` with a message naming the UID/GID it runs as and the fix (`chown`, or set `user:`).
- **User:** runs fine under any UID/GID given by `user:`. The app looks up no user database.
- **Shutdown:** on SIGTERM, it stops accepting connections, cancels running jobs (marking them `cancelled`), lets in-flight sends finish for up to 10 s, then exits `0`.
- **Logs:** go to stdout as JSON (slog), one line per request at `debug`. Every send is logged at `info`, with the user, name and category.

## Example deployment (`compose.example.yaml`)
```yaml
services:
  nzb-scout:
    image: ghcr.io/<owner>/nzb-scout:latest
    user: "1000:1000"
    read_only: true
    environment:
      TZ: Etc/UTC
      NZBSCOUT_SABNZBD_URL: http://sabnzbd:8080
      NZBSCOUT_SABNZBD_API_KEY_FILE: /run/secrets/sab_api_key
      NZBSCOUT_EASYNEWS_USERNAME: ${EASYNEWS_USER}
      NZBSCOUT_EASYNEWS_PASSWORD: ${EASYNEWS_PASS}
      NZBSCOUT_PROVIDERS_PRIMARY_HOST: news.example.com
      NZBSCOUT_PROVIDERS_PRIMARY_USERNAME: ${NNTP_USER}
      NZBSCOUT_PROVIDERS_PRIMARY_PASSWORD: ${NNTP_PASS}
    volumes:
      - ./config.yaml:/config/config.yaml:ro   # optional
      - ./data:/data
    secrets: [sab_api_key]
    ports: ["8080:8080"]                       # or: expose only to the reverse proxy
    restart: unless-stopped
secrets:
  sab_api_key:
    file: ./secrets/sab_api_key
```

## Reverse proxy
- **Placement:** put the app behind a proxy that does forward-auth, and pass the authenticated user in one of `server.trusted_user_headers`.
- **SSE:** proxies must not buffer `/api/v1/jobs/*/events`. The app sends `X-Accel-Buffering: no` and `Cache-Control: no-cache`.
- **Exposure:** don't publish the app's port where untrusted clients can reach it unless `server.api_key` is set. See api.md §Auth.

Deployment details for a particular environment (hostnames, proxy config, secrets) belong in that environment's own repository, not here.
