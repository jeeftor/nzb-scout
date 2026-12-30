#!/bin/sh
set -eu

# The hosted Linux runner shares loopback between SABnzbd and the host fixtures.
cd "$(dirname "$0")/.."
if [ ! -x bin/nzb-scout ]; then
  printf '%s\n' 'Run make build before starting the integration test.' >&2
  exit 1
fi

SCOUT_INTEGRATION_DIR=$(mktemp -d)
export SCOUT_INTEGRATION_DIR
container="nzb-scout-integration-${SCOUT_INTEGRATION_DIR##*.}"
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

mkdir -p "$SCOUT_INTEGRATION_DIR/sab" "$SCOUT_INTEGRATION_DIR/archive"
printf '%s\n' nzb-scout-header-archive-v1 > "$SCOUT_INTEGRATION_DIR/archive/.nzb-scout-header-archive"
cat > "$SCOUT_INTEGRATION_DIR/config.yaml" <<CONFIG
server:
  listen: '127.0.0.1:18080'
  base_url: 'http://127.0.0.1:18080'
data_dir: '$SCOUT_INTEGRATION_DIR/data'
header_archive_dir: '$SCOUT_INTEGRATION_DIR/archive'
engines:
  - { name: nzbindex, enabled: true }
  - { name: binsearch, enabled: false }
  - { name: nzbking, enabled: false }
  - { name: easynews, enabled: false }
  - { name: directsearch, enabled: true, provider: primary, groups: [alt.binaries.fixture], connections: 1 }
CONFIG

cat > "$SCOUT_INTEGRATION_DIR/sab/sabnzbd.ini" <<'CONFIG'
[misc]
host = 127.0.0.1
port = 18081
api_key = 0123456789abcdef0123456789abcdef
nzb_key = fedcba9876543210fedcba9876543210
check_new_rel = 0
download_dir = /config/incomplete
complete_dir = /config/complete
enable_https = 0
deobfuscate_final_filenames = 0
[servers]
[[primary]]
host = 127.0.0.1
port = 11119
username = fixture-user
password = fixture-password
ssl = 0
connections = 1
enable = 1
[categories]
[[fixture]]
name = fixture
dir = fixture
CONFIG

python3 integration/fixtures/nntp.py seed "$SCOUT_INTEGRATION_DIR/expected"
python3 integration/fixtures/nntp.py serve --host 127.0.0.1 --port 11119 --resume-marker "$SCOUT_INTEGRATION_DIR/resume-overview" &
nntp_pid=$!

image=lscr.io/linuxserver/sabnzbd:5.1.3@sha256:a3f7aef32b8c534b85ebe4880423c2c9d783f0b23be8402c6c9593779bf44b52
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
  -v "$SCOUT_INTEGRATION_DIR/sab:/config" "$image" >/dev/null

if ! curl -fsS --retry 30 --retry-delay 1 --retry-connrefused --max-time 2 \
  'http://127.0.0.1:18081/api?mode=version&output=json' >/dev/null; then
  docker logs "$container"
  exit 1
fi

export NZBSCOUT_SERVER_SETUP_KEY=fixture-setup-key
cd web
npx --no-install playwright test --config playwright.integration.config.ts download.spec.ts
