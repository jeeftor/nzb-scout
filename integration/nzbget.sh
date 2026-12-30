#!/bin/sh
set -eu

# The hosted Linux runner shares loopback between NZBGet and the host fixtures.
cd "$(dirname "$0")/.."
if [ ! -x bin/nzb-scout ]; then
  printf '%s\n' 'Run make build before starting the integration test.' >&2
  exit 1
fi

SCOUT_INTEGRATION_DIR=$(mktemp -d)
export SCOUT_INTEGRATION_DIR
container="nzb-scout-nzbget-${SCOUT_INTEGRATION_DIR##*.}"
nntp_pid=
cleanup() {
  if [ -n "$nntp_pid" ]; then
    kill "$nntp_pid" 2>/dev/null || true
    wait "$nntp_pid" 2>/dev/null || true
  fi
  docker rm -f "$container" >/dev/null 2>&1 || true
  rm -rf "$SCOUT_INTEGRATION_DIR"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

mkdir -p "$SCOUT_INTEGRATION_DIR/nzbget" "$SCOUT_INTEGRATION_DIR/archive"
printf '%s\n' nzb-scout-header-archive-v1 > "$SCOUT_INTEGRATION_DIR/archive/.nzb-scout-header-archive"
cat > "$SCOUT_INTEGRATION_DIR/config.yaml" <<CONFIG
server:
  listen: '127.0.0.1:18080'
  base_url: 'http://127.0.0.1:18080'
data_dir: '$SCOUT_INTEGRATION_DIR/data'
header_archive_dir: '$SCOUT_INTEGRATION_DIR/archive'
download_client: nzbget
providers:
  - { name: primary, host: 127.0.0.1, port: 11119, tls: false, username: fixture-user, password: fixture-password, connections: 2 }
engines:
  - { name: nzbindex, enabled: false }
  - { name: binsearch, enabled: false }
  - { name: nzbking, enabled: false }
  - { name: easynews, enabled: false }
  - { name: directsearch, enabled: true, provider: primary, groups: [alt.binaries.fixture], connections: 1 }
CONFIG

cat > "$SCOUT_INTEGRATION_DIR/nzbget/nzbget.conf" <<'CONFIG'
MainDir=/config
DestDir=/config/complete
InterDir=/config/incomplete
ControlIP=127.0.0.1
ControlPort=18082
ControlUsername=fixture-nzbget
ControlPassword=fixture-nzbget-password
Category1.Name=fixture
Server1.Active=yes
Server1.Host=127.0.0.1
Server1.Port=11119
Server1.Username=fixture-user
Server1.Password=fixture-password
Server1.Encryption=no
Server1.Connections=1
CONFIG

python3 integration/fixtures/nntp.py seed "$SCOUT_INTEGRATION_DIR/expected"
# This test never cancels an archive run, so release the fixture's pause up front.
touch "$SCOUT_INTEGRATION_DIR/resume-overview"
python3 integration/fixtures/nntp.py serve --host 127.0.0.1 --port 11119 --resume-marker "$SCOUT_INTEGRATION_DIR/resume-overview" &
nntp_pid=$!

image=lscr.io/linuxserver/nzbget:v26.3-ls278@sha256:481dd915f49ab3f83cc3b139d3b5f9e2464fcac0f20f82fe947263b73b0e9c97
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
  -v "$SCOUT_INTEGRATION_DIR/nzbget:/config" "$image" >/dev/null

if ! curl -fsS --retry 30 --retry-delay 1 --retry-all-errors --max-time 2 \
  -u fixture-nzbget:fixture-nzbget-password 'http://127.0.0.1:18082/jsonrpc/version' >/dev/null; then
  docker logs "$container"
  exit 1
fi

export NZBSCOUT_SERVER_SETUP_KEY=fixture-setup-key
cd web
npx --no-install playwright test --config playwright.integration.config.ts nzbget.spec.ts
