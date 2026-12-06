#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TARGET_DIR="${EVE_BIN_DIR:-$HOME/.local/bin}"
TARGET="$TARGET_DIR/eve"
TEMPORARY="$TARGET_DIR/.eve.new.$$"

mkdir -p "$TARGET_DIR"
if [[ ! -d "$TARGET_DIR/eve-libs-b12910" ]]; then
  cp -R "$ROOT/dist/eve-libs-b12910" "$TARGET_DIR/.eve-libs-b12910.$$"
  mv "$TARGET_DIR/.eve-libs-b12910.$$" "$TARGET_DIR/eve-libs-b12910"
fi
trap 'rm -f "$TEMPORARY"' EXIT
install -m 0755 "$ROOT/dist/eve" "$TEMPORARY"
mv -f "$TEMPORARY" "$TARGET"
trap - EXIT

case "$(uname -s)" in
  Darwin)
    PLIST="$HOME/Library/LaunchAgents/com.eve.service.plist"
    if [[ -f "$PLIST" ]]; then
      launchctl unload "$PLIST" 2>/dev/null || true
      launchctl load "$PLIST"
    fi
    ;;
  Linux)
    systemctl --user try-restart eve.service 2>/dev/null || true
    ;;
esac

printf 'Installed %s atomically\n' "$TARGET"
