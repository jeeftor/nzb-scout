#!/bin/sh
set -eu

image=${1:?Pass the Docker image to check.}
repo=$(CDPATH='' cd "$(dirname "$0")/.." && pwd)
fixture=$(mktemp -d)
project=$(printf 'nzb-scout-smoke-%s' "${fixture##*.}" | tr '[:upper:]' '[:lower:]')

compose() {
    docker compose --project-name "$project" --project-directory "$fixture" \
        --env-file /dev/null -f "$fixture/compose.example.yaml" "$@"
}

cleanup() {
    compose down --volumes >/dev/null || true
    rm -rf "$fixture"
}

export NZBSCOUT_IMAGE="$image" SABNZBD_URL=http://127.0.0.1:9
export EASYNEWS_USER='' EASYNEWS_PASS='' NNTP_HOST=news.invalid NNTP_USER='' NNTP_PASS=''
cp "$repo/compose.example.yaml" "$fixture/compose.example.yaml"
mkdir -m 0700 "$fixture/secrets"
printf '%s\n' 'fixture-api-key' > "$fixture/secrets/sab_api_key"
chmod 0444 "$fixture/secrets/sab_api_key"
trap cleanup EXIT

if ! compose up --detach --pull never --wait --wait-timeout 60; then
    compose logs >&2
    exit 1
fi

container=$(compose ps --quiet nzb-scout)
test "$(docker inspect --format '{{.HostConfig.ReadonlyRootfs}} {{.Config.User}}' "$container")" = 'true 65532:65532'
test "$(curl --fail --silent --show-error --max-time 5 --noproxy '*' http://127.0.0.1:8080/healthz)" = 'ok'
docker cp "$container:/config/config.yaml" "$fixture/config.yaml"
docker cp "$container:/data/nzb-scout.db" "$fixture/nzb-scout.db"
test -s "$fixture/config.yaml"
test -s "$fixture/nzb-scout.db"
printf '%s\n' 'Compose started with a read-only root, mounted secret, and fresh named volumes.'
