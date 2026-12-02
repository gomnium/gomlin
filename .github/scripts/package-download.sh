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

native_path() {
  if [[ "$target" == windows-* ]]; then
    cygpath -aw "$1"
  else
    printf '%s\n' "$1"
  fi
}

export CGO_ENABLED=1
suffix=$(go env GOEXE)
if [[ "$target" == windows-* ]]; then
  export CC=gcc
  if [[ "$("$CC" -dumpmachine)" != x86_64-w64-mingw32* ]]; then
    echo "Expected a native MinGW-w64 x64 C compiler for SQLite" >&2
    exit 1
  fi
  flags+=" -extldflags=-static"
fi
go test ./cmd/gomlin ./internal/client ./internal/model
if [[ "$target" == windows-* ]]; then
  go test ./internal/planner ./internal/state ./internal/filelock ./internal/winprocess
  go test ./internal/engine -run '^TestWindowsVerificationUsesGitShell$'
  go test ./internal/acp -run 'TestWindows|TestACPServiceUserLogin'
fi
for binary in gomlin gomlin-server; do
  go build -trimpath -ldflags="$flags" -o "$(native_path "$scratch/archive/$binary$suffix")" "./cmd/$binary"
done
if [[ "$target" == windows-* ]]; then
  sed 's@/var/lib/gomlin@C:/Gomlin/state@g; s@/etc/gomlin@C:/Gomlin/config@g' examples/server.json > "$scratch/archive/server.example.json"
  asset="$out/gomlin-$target.zip"
  (cd "$scratch/archive" && python -m zipfile -c "$(native_path "$asset")" gomlin.exe gomlin-server.exe server.example.json LICENSE)
  python -m zipfile -e "$(native_path "$asset")" "$(native_path "$scratch/smoke")"
else
  cp examples/server.json "$scratch/archive/server.example.json"
  asset="$out/gomlin-$target.tar.gz"
  tar -czf "$asset" -C "$scratch/archive" gomlin gomlin-server server.example.json LICENSE
  tar -xzf "$asset" -C "$scratch/smoke"
fi
for binary in gomlin gomlin-server; do
  "$scratch/smoke/$binary$suffix" --version | grep -F "$revision"
done
"$scratch/smoke/gomlin-server$suffix" --check-config --config "$(native_path "$scratch/smoke/server.example.json")"
python .github/scripts/smoke-download.py "$(native_path "$scratch/smoke")" "$revision"
