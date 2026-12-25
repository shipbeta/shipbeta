#!/usr/bin/env bash
# Puts the shipbeta tool in $RUNNER_TEMP. A release version of the action
# downloads the matching tool; any other version builds it from the same source.
set -euo pipefail
out=$RUNNER_TEMP/shipbeta-tool
mkdir -p "$out"

if [[ ${ACTION_REPOSITORY:-} == shipbeta/shipbeta && ${ACTION_REF:-} =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  case $RUNNER_OS in Linux) os=linux ;; macOS) os=darwin ;; Windows) os=windows ;; *) echo "::error::ShipBeta doesn't support $RUNNER_OS."; exit 1 ;; esac
  case $RUNNER_ARCH in X64) arch=amd64 ;; ARM64) arch=arm64 ;; *) echo "::error::ShipBeta doesn't support $RUNNER_ARCH."; exit 1 ;; esac
  name=shipbeta_${os}_${arch}.tar.gz
  base=https://github.com/shipbeta/shipbeta/releases/download/$ACTION_REF
  cd "$out"
  curl -fsSL --retry 3 -o "$name" "$base/$name"
  curl -fsSL --retry 3 -o checksums.txt "$base/checksums.txt"
  want=$(awk -v n="$name" '$2 == n { print $1 }' checksums.txt)
  got=$( (sha256sum "$name" 2>/dev/null || shasum -a 256 "$name") | cut -d' ' -f1)
  if [[ -z $want || $want != "$got" ]]; then
    echo "::error::The downloaded tool doesn't match its checksum."
    exit 1
  fi
  tar -xzf "$name"
else
  if ! command -v go >/dev/null; then
    echo "::error::Use a release version of this action, such as shipbeta/shipbeta/action@v1.0.0, or install Go first."
    exit 1
  fi
  exe=; [[ $RUNNER_OS == Windows ]] && exe=.exe
  cd "$GITHUB_ACTION_PATH/.."
  CGO_ENABLED=0 GOWORK=off go build -trimpath -o "$out/shipbeta$exe" ./cmd/shipbeta
fi
"$out/shipbeta" version
