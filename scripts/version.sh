#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

usage() {
  printf 'Usage: %s <patch|minor|v0.x.y|v1.x.y>\n' "$0" >&2
  exit 1
}

[[ $# == 1 ]] || usage
git rev-parse --verify HEAD >/dev/null
latest="$(git tag --list 'v[01].*' --sort=-version:refname | grep -E '^v(0|1)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' | head -n 1 || true)"

case "$1" in
  patch|minor)
    if [[ -z "$latest" ]]; then
      printf 'No stable version tag found; specify the first version explicitly (for example v0.1.0).\n' >&2
      exit 1
    fi
    IFS=. read -r major minor patch <<< "${latest#v}"
    if [[ "$1" == patch ]]; then
      patch=$((patch + 1))
    else
      minor=$((minor + 1))
      patch=0
    fi
    version="v${major}.${minor}.${patch}"
    ;;
  *) version="$1" ;;
esac

if [[ ! "$version" =~ ^v(0|1)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
  printf 'Expected a stable v0.x.y or v1.x.y version. Go modules v2+ require a different module path.\n' >&2
  exit 1
fi

if [[ -n "$latest" ]]; then
  IFS=. read -r current_major current_minor current_patch <<< "${latest#v}"
  IFS=. read -r next_major next_minor next_patch <<< "${version#v}"
  if (( next_major < current_major || (next_major == current_major && next_minor < current_minor) || (next_major == current_major && next_minor == current_minor && next_patch <= current_patch) )); then
    printf 'Version %s must be greater than the latest local stable tag %s.\n' "$version" "$latest" >&2
    exit 1
  fi
fi

if git rev-parse --verify --quiet "refs/tags/$version" >/dev/null; then
  printf 'Tag %s already exists.\n' "$version" >&2
  exit 1
fi

printf '%s\n' "$version"
