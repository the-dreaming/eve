#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${VERSION:-$(git -C "$ROOT" describe --tags --always --dirty)}"
COMMIT="${COMMIT:-$(git -C "$ROOT" rev-parse --short HEAD)}"
BUILD_DATE="${BUILD_DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
LLAMA_VERSION="b12910"
LLAMA_REVISION="6d0716cff4966cb587c758b1c1baec13ee950fcd"
BUILD_DIR="${EVE_LLAMA_BUILD_DIR:-${TMPDIR:-/tmp}/eve-llama.cpp-${LLAMA_VERSION}}"

use_fresh_checkout() {
  BUILD_DIR="$(mktemp -d "${TMPDIR:-/tmp}/eve-native-clean.XXXXXX")/llama.cpp"
  printf 'Downloading llama.cpp %s into %s; existing checkouts are preserved.\n' "$LLAMA_VERSION" "$BUILD_DIR" >&2
}

if [[ "${EVE_LLAMA_FRESH:-0}" == "1" ]]; then
  use_fresh_checkout
elif [[ -e "$BUILD_DIR" ]] && {
  ! git -C "$BUILD_DIR" rev-parse --verify HEAD >/dev/null 2>&1 ||
  [[ -n "$(git -C "$BUILD_DIR" rev-parse --show-prefix)" ]] ||
  [[ "$(git -C "$BUILD_DIR" rev-parse HEAD)" != "$LLAMA_REVISION" ]]
}; then
  printf 'The checkout at %s is incomplete or is not llama.cpp %s (%s).\n' "$BUILD_DIR" "$LLAMA_VERSION" "$LLAMA_REVISION" >&2
  printf 'Download the correct version into a new directory? Existing files will not be changed. [y/N] ' >&2
  if [[ -t 0 ]] && read -r answer && [[ "$answer" =~ ^([yY]|[yY][eE][sS]|[sS]|[sS][iI][mM])$ ]]; then
    use_fresh_checkout
  else
    printf '\nTo download and build a clean checkout, run:\n  EVE_LLAMA_FRESH=1 ./scripts/build-eve.sh\n' >&2
    exit 1
  fi
fi

(cd "$ROOT" && go mod download github.com/the-dreaming/lucien)
LUCIEN_DIR="$(cd "$ROOT" && go list -m -f '{{.Dir}}' github.com/the-dreaming/lucien)"
if [[ -z "$LUCIEN_DIR" || ! -f "$LUCIEN_DIR/scripts/build-native.sh" ]]; then
  printf 'Cannot locate Lucien native build script in module directory: %s\n' "$LUCIEN_DIR" >&2
  exit 1
fi

LUCIEN_LLAMA_BUILD_DIR="$BUILD_DIR" LUCIEN_PORTABLE="${EVE_PORTABLE:-0}" \
  bash "$LUCIEN_DIR/scripts/build-native.sh"
mkdir -p "$ROOT/dist"
rm -rf "$ROOT/dist/eve-libs-b12910"
cp -R "$BUILD_DIR/build/install/lib" "$ROOT/dist/eve-libs-b12910"
CGO_ENABLED=0 go build -C "$ROOT" \
  -ldflags "-X eve/internal/buildinfo.Version=$VERSION -X eve/internal/buildinfo.Commit=$COMMIT -X eve/internal/buildinfo.Date=$BUILD_DATE" \
  -o "$ROOT/dist/eve" ./cmd/eve
printf 'Built %s\n' "$ROOT/dist/eve"
