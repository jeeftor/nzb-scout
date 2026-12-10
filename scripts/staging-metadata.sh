#!/usr/bin/env bash
set -euo pipefail

# Select the candidate version and its tree-scoped GHCR staging names.
tree=$(git rev-parse 'HEAD^{tree}')
owner=$(printf '%s' "$GITHUB_REPOSITORY_OWNER" | tr '[:upper:]' '[:lower:]')
printf 'tree=%s\nimage=ghcr.io/%s/nzb-scout\n' "$tree" "$owner" >> "$GITHUB_OUTPUT"
semver='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
version=$(awk '/^## /{print $2; exit}' CHANGELOG.md)
count=1
if [[ $version =~ $semver ]] &&
   refs=$(gh api "repos/$GITHUB_REPOSITORY/git/matching-refs/tags/v$version" --jq '.[].ref' 2>/dev/null); then
  if printf '%s\n' "$refs" | grep -qxF "refs/tags/v$version"; then
    count=1
  else
    count=0
  fi
fi
push=false
if [[ $version =~ $semver && $count == "0" &&
      ( $GITHUB_EVENT_NAME != pull_request || ( -n "$HEAD_REPO" && "$HEAD_REPO" == "$GITHUB_REPOSITORY" ) ) ]]; then
  push=true
fi
if [[ $push == true ]]; then
  printf 'version=%s\npush=true\n' "$version" >> "$GITHUB_OUTPUT"
else
  printf 'version=dev\npush=false\n' >> "$GITHUB_OUTPUT"
fi
