#!/bin/sh
set -eu

image=${1:?Pass the Docker image to check.}
shift
size=$(docker image inspect --format '{{.Size}}' "$image")
if [ "$size" -ge 25000000 ]; then
    printf 'Image size is %s bytes. The limit is under 25 MB.\n' "$size" >&2
    exit 1
fi
printf 'Image size: %s bytes\n' "$size"

container=$(docker run --detach --read-only --user 12345:12345 --network none "$@" \
    --env NZBSCOUT_LOG_LEVEL=error \
    --tmpfs /config:rw,uid=12345,gid=12345,mode=0700 \
    --tmpfs /data:rw,uid=12345,gid=12345,mode=0700 "$image")
trap 'docker rm -f "$container" >/dev/null' EXIT

attempt=0
while [ "$attempt" -lt 30 ]; do
    if docker exec "$container" /nzb-scout healthcheck >/dev/null 2>&1; then
        printf '%s\n' 'Health check passed with a read-only root as UID 12345.'
        expected_version=$(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.version"}}' "$image")
        expected_commit=$(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$image")
        version=$(docker exec "$container" /nzb-scout version)
        case "$version" in
            "nzb-scout $expected_version (commit $expected_commit, built "*) printf '%s\n' "$version" ;;
            *) printf '%s\n' 'The executable version does not match the image labels.' >&2; exit 1 ;;
        esac
        docker logs "$container" | sed -n '1p' | jq -e --arg version "$expected_version" --arg commit "$expected_commit" \
            '.msg == ("VERSION " + $version + " | Starting nzb-scout") and .version == $version and .commit == $commit and (.buildDate | length > 0)' >/dev/null
        printf '%s\n' 'Startup version verified in docker logs.'
        exit 0
    fi
    if [ "$(docker inspect --format '{{.State.Running}}' "$container")" != true ]; then
        break
    fi
    attempt=$((attempt + 1))
    sleep 1
done

printf '%s\n' 'The container did not pass its health check.' >&2
docker logs "$container" >&2
exit 1
