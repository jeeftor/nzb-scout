#!/bin/sh
set -eu

image=${1:?Pass the Docker image to check.}
uid=$(id -u)
gid=$(id -g)
if [ "$uid" -eq 0 ]; then
    printf '%s\n' 'Run the config bind smoke as a non-root Docker user.' >&2
    exit 1
fi

fixture=$(mktemp -d)
config="$fixture/config.yaml"
reply="$fixture/settings.json"
container=''

remove_container() {
    if [ -n "$container" ]; then
        docker rm --force --volumes "$container" >/dev/null || return 1
        container=''
    fi
}

cleanup() {
    remove_container || true
    rm -rf "$fixture"
}
trap cleanup EXIT

http() {
    curl --silent --show-error --max-time 5 --noproxy '*' "$@"
}

wait_for_settings() {
    attempt=0
    while [ "$attempt" -lt 30 ]; do
        if http --fail "$settings_url" --output "$reply" 2>/dev/null; then
            return 0
        fi
        if [ "$(docker inspect --format '{{.State.Running}}' "$container")" != true ]; then
            break
        fi
        attempt=$((attempt + 1))
        sleep 1
    done
    printf '%s\n' 'The bind-mounted container did not serve Settings.' >&2
    docker logs "$container" >&2
    return 1
}

run_container() {
    container=$(docker run --detach --pull never --read-only --user "$uid:$gid" \
        --publish 127.0.0.1::8080 \
        --tmpfs "/data:rw,uid=$uid,gid=$gid,mode=0700" \
        --mount "type=bind,source=$config,target=/mounted-config.yaml$1" \
        --env NZBSCOUT_CONFIG=/mounted-config.yaml \
        --env NZBSCOUT_SABNZBD_URL=http://127.0.0.1:9 "$image")
    test "$(docker inspect --format '{{.HostConfig.ReadonlyRootfs}} {{.Config.User}}' "$container")" = "true $uid:$gid"
    settings_url="http://$(docker port "$container" 8080/tcp)/api/v1/config"
    wait_for_settings
}

patch_category() {
    http --request PATCH --header 'Content-Type: application/json' \
        --data "{\"sabnzbd\":{\"category\":\"$1\"}}" \
        --write-out '%{http_code}' --output "$reply" "$settings_url"
}

printf '%s\n' 'sabnzbd:' '  category: fixture-before' > "$config"
chmod 0600 "$config"
original_inode=$(stat -c '%d:%i' "$config")

run_container ''
jq -e '.restartRequired == false and (.fields["sabnzbd.category"] | .value == "fixture-before" and .editable and .source == "file")' "$reply" >/dev/null
test "$(patch_category 'test')" = 200
jq -e '.restartRequired and (.fields["sabnzbd.category"] | .value == "fixture-before" and .pending == "test" and .editable)' "$reply" >/dev/null
test "$(stat -c '%d:%i' "$config")" = "$original_inode"
test "$(stat -c '%a' "$config")" = 600
# The YAML encoder may quote string values. Check the value and keep the
# resulting bytes for the read-only assertion below.
awk '$1 == "category:" && ($2 == "test" || $2 == "\"test\"" || $2 == "\047test\047") { found = 1 } END { exit !found }' "$config"
cp "$config" "$fixture/expected.yaml"

docker restart "$container" >/dev/null
settings_url="http://$(docker port "$container" 8080/tcp)/api/v1/config"
wait_for_settings
jq -e '.restartRequired == false and (.fields["sabnzbd.category"] | .value == "test" and .source == "file" and (has("pending") | not))' "$reply" >/dev/null
test "$(stat -c '%d:%i' "$config")" = "$original_inode"
remove_container

run_container ',readonly'
jq -e '.readOnly and (.fields["sabnzbd.category"] | .value == "test" and (.editable | not))' "$reply" >/dev/null
test "$(patch_category 'fixture-rejected')" = 409
jq -e '.error.code == "config_locked"' "$reply" >/dev/null
cmp "$fixture/expected.yaml" "$config"
test "$(stat -c '%d:%i' "$config")" = "$original_inode"
printf '%s\n' 'Writable Settings kept the file inode and survived restart. Read-only Settings rejected the edit.'
