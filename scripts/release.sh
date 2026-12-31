#!/usr/bin/env bash
set -euo pipefail

sha=$(git rev-parse HEAD)
if [[ $sha != "$GITHUB_SHA" ]]; then
  echo "Checkout does not match the published image commit" >&2
  exit 1
fi
day=$(date -u -d "@$(git show -s --format=%ct HEAD)" +%Y.%m.%d)
short=${sha:0:7}
tag="v$day-$short"

# The image and GitHub release must use the same commit date, even across midnight.
if [[ ${1:-} == --print-tag ]]; then
  echo "$tag"
  exit 0
fi

# A rerun must never replace an existing release or promote an older commit.
if gh release view "$tag" >/dev/null 2>&1; then
  echo "Already published $tag"
  exit 0
fi
head_sha=$(gh api "repos/$GITHUB_REPOSITORY/commits/master" --jq .sha)
if [[ $sha != "$head_sha" ]]; then
  echo "A newer push will include these changes"
  exit 0
fi

previous=$(gh release view --json tagName --jq .tagName)
git merge-base --is-ancestor "$previous" HEAD
notes=$(mktemp)
trap 'rm -f "$notes"' EXIT

# GitHub generates the PR list. Include changes pushed outside merge commits too.
{
  echo '## Docker images'
  echo
  echo 'Linux amd64 and arm64'
  echo
  echo '```sh'
  echo "docker pull ronnieroller/media-roller:sha-$short"
  echo "docker pull ghcr.io/rroller/media-roller:sha-$short"
  echo '```'
  echo
  changes=$(git log --first-parent --no-merges --format='- %s (%h)' "$previous..HEAD")
  if [[ -n $changes ]]; then
    printf '## Commit summary\n\n%s\n\n' "$changes"
  fi
} > "$notes"

gh release create "$tag" --target "$sha" --latest \
  --title "Media Roller $day · $short" \
  --notes-file "$notes" --generate-notes --notes-start-tag "$previous"
