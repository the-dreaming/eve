#!/usr/bin/env bash
set -euo pipefail

SOURCE="$(cd "$(dirname "$0")" && pwd)/build-eve.sh"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
mkdir -p "$WORK/project/scripts" "$WORK/bin" "$WORK/lucien/scripts" "$WORK/tmp"
cp "$SOURCE" "$WORK/project/scripts/build-eve.sh"
export TEST_WORK="$WORK" TMPDIR="$WORK/tmp" VERSION=test COMMIT=test BUILD_DATE=test
export PATH="$WORK/bin:$PATH"
unset EVE_LLAMA_FRESH

cat > "$WORK/bin/go" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if [[ "$1" == mod && "$2" == download && "$3" == github.com/the-dreaming/lucien ]]; then
  touch "$TEST_WORK/module-downloaded"
elif [[ "$1" == list ]]; then
  if [[ -f "$TEST_WORK/module-downloaded" && "${TEST_EMPTY_MODULE_DIR:-0}" != 1 ]]; then
    printf '%s/lucien\n' "$TEST_WORK"
  fi
elif [[ "$1" != build ]]; then
  printf 'Unexpected go command: %s\n' "$*" >&2
  exit 1
fi
EOF
cat > "$WORK/lucien/scripts/build-native.sh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$LUCIEN_LLAMA_BUILD_DIR" > "$TEST_WORK/native-directory"
mkdir -p "$LUCIEN_LLAMA_BUILD_DIR/build/install/lib"
printf 'native library' > "$LUCIEN_LLAMA_BUILD_DIR/build/install/lib/libllama.test"
EOF
chmod +x "$WORK/bin/go"

# An incomplete checkout must not be modified; unattended builds get a remedy.
export EVE_LLAMA_BUILD_DIR="$WORK/incomplete"
mkdir -p "$EVE_LLAMA_BUILD_DIR"
printf 'preserve' > "$EVE_LLAMA_BUILD_DIR/sentinel"
if bash "$WORK/project/scripts/build-eve.sh" </dev/null > "$WORK/output" 2>&1; then
  echo 'Expected incomplete checkout to require confirmation' >&2
  exit 1
fi
grep -q 'EVE_LLAMA_FRESH=1' "$WORK/output"
[[ "$(< "$EVE_LLAMA_BUILD_DIR/sentinel")" == preserve ]]
[[ ! -e "$WORK/native-directory" ]]

# Explicit fresh builds use a new path and leave the old checkout untouched.
EVE_LLAMA_FRESH=1 bash "$WORK/project/scripts/build-eve.sh" > "$WORK/output" 2>&1
[[ "$(< "$WORK/native-directory")" != "$EVE_LLAMA_BUILD_DIR" ]]
[[ "$(< "$EVE_LLAMA_BUILD_DIR/sentinel")" == preserve ]]
[[ -f "$WORK/project/dist/eve-libs-b12910/libllama.test" ]]

# A cold module cache must be populated before resolving Lucien's directory.
rm -f "$WORK/module-downloaded"
# A nonexistent checkout is delegated to Lucien for the pinned download.
export EVE_LLAMA_BUILD_DIR="$WORK/new-checkout"
bash "$WORK/project/scripts/build-eve.sh" > "$WORK/output" 2>&1
[[ "$(< "$WORK/native-directory")" == "$EVE_LLAMA_BUILD_DIR" ]]
[[ -f "$WORK/module-downloaded" ]]

# An empty module directory fails clearly before invoking the native build.
export EVE_LLAMA_BUILD_DIR="$WORK/empty-module-checkout"
rm -f "$WORK/native-directory"
if TEST_EMPTY_MODULE_DIR=1 bash "$WORK/project/scripts/build-eve.sh" > "$WORK/output" 2>&1; then
  echo 'Expected empty module directory to fail' >&2
  exit 1
fi
grep -q 'Cannot locate Lucien native build script' "$WORK/output"
[[ ! -e "$WORK/native-directory" ]]
printf 'Build checkout recovery tests passed.\n'
