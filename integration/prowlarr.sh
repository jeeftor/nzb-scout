#!/bin/sh
set -eu

# The hosted Linux runner shares loopback between Prowlarr and the host fixtures.
cd "$(dirname "$0")/.."
if [ ! -x bin/nzb-scout ]; then
  printf '%s\n' 'Run make build before starting the integration test.' >&2
  exit 1
fi

SCOUT_INTEGRATION_DIR=$(mktemp -d)
export SCOUT_INTEGRATION_DIR
container="nzb-scout-integration-prowlarr-${SCOUT_INTEGRATION_DIR##*.}"
indexer_pid=
cleanup() {
  if [ -n "$indexer_pid" ]; then
    kill "$indexer_pid" 2>/dev/null || true
    wait "$indexer_pid" 2>/dev/null || true
  fi
  docker rm -f "$container" >/dev/null 2>&1 || true
  rm -rf "$SCOUT_INTEGRATION_DIR"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

mkdir -p "$SCOUT_INTEGRATION_DIR/prowlarr"
cat > "$SCOUT_INTEGRATION_DIR/config.yaml" <<CONFIG
server:
  listen: '127.0.0.1:18080'
  base_url: 'http://127.0.0.1:18080'
data_dir: '$SCOUT_INTEGRATION_DIR/data'
engines:
  # One built-in engine must stay enabled until Prowlarr is connected.
  - { name: nzbindex, enabled: true }
  - { name: binsearch, enabled: false }
  - { name: easynews, enabled: false }
  - { name: directsearch, enabled: false }
CONFIG

cat > "$SCOUT_INTEGRATION_DIR/prowlarr/config.xml" <<'CONFIG'
<Config>
  <BindAddress>127.0.0.1</BindAddress>
  <Port>18083</Port>
  <ApiKey>0123456789abcdef0123456789abcdef</ApiKey>
  <AuthenticationMethod>External</AuthenticationMethod>
  <LaunchBrowser>False</LaunchBrowser>
  <AnalyticsEnabled>False</AnalyticsEnabled>
</Config>
CONFIG

python3 integration/fixtures/nntp.py seed "$SCOUT_INTEGRATION_DIR/expected"
python3 integration/fixtures/newznab.py --port 18084 --nzb "$SCOUT_INTEGRATION_DIR/expected/alice-wonderland-1865.nzb" &
indexer_pid=$!

image=lscr.io/linuxserver/prowlarr:3.2.1.5871-ls175@sha256:1e7ebf860496bf38d1fd2886a8589ec13b833f56f41e5a02f2ced826292673ae
for delay in 1 3 0; do
  if docker pull "$image"; then
    break
  fi
  if [ "$delay" -eq 0 ]; then
    exit 1
  fi
  sleep "$delay"
done
# INTEGRATION_DOCKER_ARGS lets a shared host add limits such as --cpuset-cpus.
# shellcheck disable=SC2086
docker run --detach --pull never --name "$container" --network host ${INTEGRATION_DOCKER_ARGS:-} \
  -e "PUID=$(id -u)" -e "PGID=$(id -g)" \
  -v "$SCOUT_INTEGRATION_DIR/prowlarr:/config" "$image" >/dev/null

if ! curl -fsS --retry 60 --retry-delay 1 --retry-all-errors --max-time 2 \
  -H 'X-Api-Key: 0123456789abcdef0123456789abcdef' 'http://127.0.0.1:18083/api/v1/system/status' >/dev/null; then
  docker logs "$container"
  exit 1
fi

export NZBSCOUT_SERVER_SETUP_KEY=fixture-setup-key
cd web
npx --no-install playwright test --config playwright.integration.config.ts prowlarr.spec.ts
