#!/usr/bin/env bash
# Resume the matching draft after an interrupted upload, then publish the whole set.
set -euo pipefail

cd "${1:?expected archive directory}"
repo=${GITHUB_REPOSITORY:?}
sha=${GITHUB_SHA:?}
tag="main-$sha"
title="Gomlin main ${sha:0:12}"
assets=(gomlin-linux-amd64.tar.gz gomlin-darwin-amd64.tar.gz gomlin-darwin-arm64.tar.gz gomlin-windows-amd64.zip)
sha256sum "${assets[@]}" > SHA256SUMS

main_head() {
  gh api "repos/$repo/git/ref/heads/main" --jq .object.sha
}
head_sha=$(main_head)
if [[ "$sha" != "$head_sha" ]]; then
  echo "A newer main commit is available. Skipping publication of $sha."
  exit 0
fi

remote_tag=$(git ls-remote --tags "https://github.com/$repo.git" "refs/tags/$tag" "refs/tags/$tag^{}" | awk 'END {print $1}')
if [[ -n "$remote_tag" && "$remote_tag" != "$sha" ]]; then
  echo "Tag $tag already points to a different commit" >&2
  exit 1
fi
if release=$(gh release view "$tag" -R "$repo" --json author,name,isDraft,targetCommitish); then
  if ! jq -e --arg sha "$sha" --arg title "$title" \
      '.author.login == "github-actions[bot]" and .targetCommitish == $sha and .name == $title' \
      <<< "$release" >/dev/null; then
    echo "An unrelated release already uses $tag" >&2
    exit 1
  fi
  if [[ $(jq -r .isDraft <<< "$release") == false ]]; then
    echo "Build $sha is already published."
    exit 0
  fi
else
  if [[ -n "$remote_tag" ]]; then
    echo "An existing tag has no matching build release: $tag" >&2
    exit 1
  fi
  gh release create "$tag" -R "$repo" --draft --target "$sha" --title "$title" \
    --notes "Built from [$sha](https://github.com/$repo/commit/$sha). Windows includes the client. Linux and macOS include the client and server."
fi

gh release upload "$tag" -R "$repo" --clobber "${assets[@]}" SHA256SUMS
head_sha=$(main_head)
if [[ "$sha" == "$head_sha" ]]; then
  gh release edit "$tag" -R "$repo" --draft=false --latest
else
  echo "Main changed during upload. Leaving $tag in draft."
fi
