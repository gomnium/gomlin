#!/usr/bin/env bash
# Build, archive and exercise the binaries on the target machine.
set -euo pipefail

target="${1:?expected GOOS-GOARCH}"
out="${2:?expected output directory}"
host="$(go env GOHOSTOS)-$(go env GOHOSTARCH)"
if [[ "$host" != "$target" ]]; then
  echo "Expected a native $target runner, got $host" >&2
  exit 1
fi

revision=$(git rev-parse HEAD)
build_time=$(git show -s --format=%cI HEAD)
short=${revision:0:12}
pkg=github.com/gomnium/gomlin/internal/buildinfo
flags="-s -w -X $pkg.release=main.$short -X $pkg.revision=$revision -X $pkg.timestamp=$build_time"
mkdir -p "$out"
out=$(cd "$out" && pwd)
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
mkdir "$scratch/archive" "$scratch/smoke"
cp LICENSE "$scratch/archive/"

if [[ "$target" == windows-* ]]; then
  export CGO_ENABLED=0
  go test ./cmd/gomlin ./internal/client
  go build -trimpath -ldflags="$flags" -o "$scratch/archive/gomlin.exe" ./cmd/gomlin
  asset="$out/gomlin-$target.zip"
  (cd "$scratch/archive" && python -m zipfile -c "$asset" gomlin.exe LICENSE)
  python -m zipfile -e "$asset" "$scratch/smoke"
  "$scratch/smoke/gomlin.exe" --version | grep -F "$revision"
else
  export CGO_ENABLED=1
  go test ./internal/model
  for binary in gomlin gomlin-server; do
    go build -trimpath -ldflags="$flags" -o "$scratch/archive/$binary" "./cmd/$binary"
  done
  asset="$out/gomlin-$target.tar.gz"
  tar -czf "$asset" -C "$scratch/archive" gomlin gomlin-server LICENSE
  tar -xzf "$asset" -C "$scratch/smoke"
  "$scratch/smoke/gomlin" --version | grep -F "$revision"
  "$scratch/smoke/gomlin-server" --version | grep -F "$revision"
  "$scratch/smoke/gomlin-server" --check-config --config examples/server.json
fi
