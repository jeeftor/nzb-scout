#!/bin/sh
set -eu

image=${1:?Pass the Docker image to check.}
repo=$(CDPATH='' cd "$(dirname "$0")/.." && pwd)
fixture=$(mktemp -d)
project=$(printf 'nzb-scout-smoke-%s' "${fixture##*.}" | tr '[:upper:]' '[:lower:]')

compose() {
    docker compose --project-name "$project" --project-directory "$fixture" \
        --env-file /dev/null "$@"
}

cleanup() {
    compose -f "$fixture/compose.yaml" down --volumes >/dev/null || true
    rm -rf "$fixture"
}

start() {
    if ! compose "$@" -f "$fixture/healthcheck.yaml" up --detach --pull never --wait --wait-timeout 60; then
        compose "$@" logs >&2
        exit 1
    fi
}

get() {
    endpoint=$1
    shift
    curl --fail --silent --show-error --max-time 5 --noproxy '*' "$@" \
        "http://127.0.0.1:8080$endpoint"
}

export NZBSCOUT_IMAGE="$image"
cp "$repo/compose.yaml" "$repo/compose.setup.yaml" "$repo/compose.example.yaml" "$fixture/"
trap cleanup EXIT
cat > "$fixture/healthcheck.yaml" <<'YAML'
services:
  nzb-scout:
    healthcheck:
      interval: 2s
YAML

start -f "$fixture/compose.yaml"
container=$(compose -f "$fixture/compose.yaml" ps --quiet nzb-scout)
test "$(docker inspect --format '{{.HostConfig.ReadonlyRootfs}} {{.Config.User}}' "$container")" = 'true 65532:65532'
test "$(get /healthz)" = 'ok'
get /readyz | jq -e '.status == "ready"' >/dev/null
get /api/v1/capabilities | jq -e '.sabConfigured == false and .checksAvailable == false' >/dev/null
get /api/v1/engines | jq -e 'map(select(.enabled) | .name) | sort == ["binsearch", "nzbindex"]' >/dev/null
docker cp "$container:/config/config.yaml" "$fixture/config.yaml"
docker cp "$container:/data/nzb-scout.db" "$fixture/nzb-scout.db"
test -s "$fixture/config.yaml"
test -s "$fixture/nzb-scout.db"

mkdir -m 0700 "$fixture/secrets"
printf '%s\n' 'fixture-setup-key' > "$fixture/secrets/setup_key"
printf '%s\n' 'fixture-api-key' > "$fixture/secrets/sab_api_key"
chmod 0444 "$fixture/secrets/setup_key" "$fixture/secrets/sab_api_key"
start -f "$fixture/compose.yaml" -f "$fixture/compose.setup.yaml"
get /api/v1/setup -H 'X-NZB-Scout-Setup-Key: fixture-setup-key' | jq -e '.setupEnabled == true' >/dev/null

export SABNZBD_URL=http://127.0.0.1:9
export EASYNEWS_USER='' EASYNEWS_PASS='' NNTP_HOST=news.invalid NNTP_USER='' NNTP_PASS=''
start -f "$fixture/compose.example.yaml"
get /readyz | jq -e '.status == "ready"' >/dev/null
get /api/v1/capabilities | jq -e '.sabConfigured == true' >/dev/null
get /api/v1/sab/health | jq -e '.status == "unavailable"' >/dev/null
printf '%s\n' 'Compose validated search-only startup, setup-key mounting, and the existing SABnzbd configuration.'
