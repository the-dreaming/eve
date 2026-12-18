# Eve

A local knowledge base for Claude Code, Codex, and Pi. A Go service keeps the embedding model loaded; hooks make short calls to the service to load bounded project context when a session starts, retrieve context before a prompt, and digest the session when it ends. Extraction and reconciliation use a local GGUF model.

**Reference:** Eve is the first woman of humanity and an immortal resident of the Dreaming. She acts as a keeper of stories and lives as a recluse in a cave within Morpheus's realm. Surrounded by ravens, she spends her time telling dark tales and safeguarding ancient memories inside her cave.

## Requirements

Release binaries support macOS and Linux on amd64 and arm64. Linux requires the system libffi runtime (for example, `libffi8` on Ubuntu). Install and authenticate at least one supported agent CLI—Codex, Claude Code, or Pi—before running setup. The selected CLI must be in `~/.local/bin` or on the background service's `PATH`, not only on an interactive shell-specific path. Linux requires a working systemd user session because Eve runs as a user service.

Setup needs internet access to download the default embedding model (about 639 MB) and generation model (4.28 GB). Extraction and reconciliation run locally.

## Install

The installer detects macOS or Linux and the current CPU architecture, downloads the matching release, verifies its SHA-256 checksum, and installs Eve atomically in `/usr/local/bin`:

```sh
curl -fsSL https://github.com/the-dreaming/eve/releases/latest/download/install.sh | sh
```

In an interactive terminal, the installer asks whether to start setup. Use `--user` to install in `~/.local/bin` without elevated permissions, or `--prefix` to choose another location:

```sh
curl -fsSL https://github.com/the-dreaming/eve/releases/latest/download/install.sh | sh -s -- --user
```

The installer does not change `PATH`. For a user installation, ensure `~/.local/bin` is included in your shell startup file, then open a new shell:

```sh
export PATH="$HOME/.local/bin:$PATH"
```

After setup, running `eve` with no arguments shows the current installation status. Commands that access the knowledge base—`search`, `ingest`, `sessions`, and `recalls`—detect a missing setup and point to `eve setup`.

## Build from source

Requirements: Go 1.26+, Git, CMake, a C/C++ compiler, and the runtime prerequisites above. Generation, embeddings, and adaptive resource control use [Lucien](https://github.com/the-dreaming/lucien) and its `llama.cpp` runtime. The production build enables CGO for Lucien host telemetry, including on Darwin. Run `CGO_ENABLED=0 go test ./...` for unit tests and the isolated CLI uninstall integration test; these do not exercise CGO-enabled telemetry. The latter builds a real executable and uses a temporary home and simulated service manager; it does not change your installation.

```sh
./scripts/build-eve.sh
./scripts/install-eve.sh
```

The build script compiles the pinned llama.cpp shared libraries for the current operating system and architecture and embeds the Git version, commit, and build date. Set `EVE_LLAMA_BUILD_DIR` to reuse a checkout, `EVE_LLAMA_FRESH=1` to download and build a clean checkout without changing existing directories, `EVE_PORTABLE=1` to disable machine-specific CPU optimizations, and `BUILD_JOBS` to limit parallelism. Eve loads the bundled libraries next to the executable, unless `LUCIEN_LLAMA_LIB` specifies a compatible library directory. The developer install script replaces the executable atomically and reloads an existing user service; this matters on macOS, where overwriting a binary used by a LaunchAgent can make the kernel reject it with `OS_REASON_CODESIGNING`. Set `EVE_BIN_DIR` to choose a development install location. Windows native execution is not validated.

To run integration tests with the real default models, including embeddings, structured generation, English/Portuguese knowledge extraction, rejection of greetings, multilingual semantic retrieval, and project isolation (missing models may be downloaded):

```sh
LUCIEN_LLAMA_LIB="$PWD/dist/eve-libs-b12910" \
  EVE_TEST_MODEL_CACHE="/path/to/models" \
  CGO_ENABLED=0 go test -count=1 -v -timeout 30m -run Integration ./internal/model
```

## Publishing a release

Run the **Release** workflow from the `main` branch in GitHub Actions. Select `explicit` and provide a version such as `v0.1.0` for the first release; subsequent releases can increment `patch` or `minor`. The workflow builds and tests macOS and Linux binaries for amd64 and arm64, then publishes their archives, `checksums.txt`, and `install.sh` to the GitHub release. The tag is created only after all builds succeed.

## Setup and use

```sh
eve setup
eve status
eve status --verbose
eve status --json
eve update
eve search "How is authentication configured?"
eve sessions list
eve sessions show <session-id>
eve recalls list
eve recalls explain <recall-id>
eve recalls feedback <recall-id> <candidate-rank> useful
eve ingest ~/Documents/Knowledge
eve ingest --project eve ./docs
eve ingest --text "Production uses PostgreSQL 17."
eve ingest --text "Production uses PostgreSQL 17."
```

`setup` is interactive. It suggests the default embedding model, lets you enter another GGUF model URI, and lets you select Codex, Claude Code, and/or Pi. All available integrations are selected by default; existing saved selections are preserved. It verifies the selected CLI executables, validates the configured models, saves the configuration, reconciles the selected hooks, registers a user-level service (LaunchAgent on macOS, systemd on Linux, or a logon task on Windows), and waits until the service reports healthy. The service listens only on `127.0.0.1` and protects its API with a local token.

`status` combines local installation checks with live service information. It reports the binary and data paths, service registration and health, model cache, selected integrations and hooks, queue depth, active and superseded knowledge, preserved sources, digested sessions, and project count. `--json` provides the same report for automation.

`update` downloads the current installer over HTTPS and asks it to replace a direct installation in the same prefix. Homebrew-managed installations are left to `brew upgrade eve`.

`search` runs the same hybrid semantic and lexical search used by the prompt hook and prints the matching active memories. It searches global memories plus memories scoped to the basename of the current working directory. Pass `--project <name>` to override that project name. Project identity is a name, not a path or detected Git root, so identically named directories share a scope.

`sessions list` shows digested sessions and active or superseded record counts. `sessions show <session-id>` displays preserved source versions and their derived knowledge. `sessions forget <session-id>` removes that session, its source versions, derived records, and recall history in one transaction; records superseded by the removed knowledge are reactivated. When providers share a session ID, pass `--provider <name>` to `show` or `forget`. Use `--provider=` for legacy data without an attributable provider. Add `--json` to any of these commands for machine-readable output.

Prompt-hook recalls are recorded locally with their session, prompt, candidate memory snapshots, ranking scores, selection status, and relevance cutoffs. `recalls list` shows the history, `recalls show <recall-id>` shows the injected memories, and `recalls explain <recall-id>` includes selected, already-present, eligible, and cut candidates. Use the labeled candidate rank from `show` or `explain` with `recalls feedback <recall-id> <candidate-rank> useful|irrelevant`; the injected position is shown separately and is not the feedback identifier. Candidates omitted from the prompt cannot receive feedback. CLI searches are not recorded as injected prompt context. All recall audit commands support `--json`.

For knowledge generation, `eve setup` suggests `qwen3:4b-instruct-2507-q8_0` and accepts another instruct GGUF model URI (`hf://` or `https://`) with a compatible chat template and a 32,768-token context. Eve downloads and verifies the model using the same `llama.cpp` runtime and model cache as embeddings. The default GGUF download is 4.28 GB. Local generation runs extraction and reconciliation for both selected clients and for manual ingestion. [Default GGUF on Hugging Face](https://huggingface.co/ggml-org/Qwen3-4B-Instruct-2507-Q8_0-GGUF/blob/main/qwen3-4b-instruct-2507-q8_0.gguf)

To tune local generation, enter values after the generation model URI. Press Enter to keep the displayed values. If you edit these fields directly in the `generation` object in `config.json`, restart the service to apply them.

| Field | Effect |
| --- | --- |
| `threads` | Positive values set the CPU inference and batch thread counts. With adaptive resources enabled, the value serves as a ceiling. Omit or use `0` for automatic selection in adaptive mode or the runtime default in manual mode. |
| `gpu_layers` | `0` disables layer offload, positive values request up to that many layers on the GPU, and `-1` or omission lets adaptive mode choose the layer budget, or uses the backend default in manual mode. |
| `microbatch_size` | Values from `1` to `2048` set the physical batch size. Smaller values can reduce working buffers. Omit or use `0` for `2048`. |
| `adaptive_resources` | Opt in to host-aware CPU thread selection, GPU offload adjustment, and waiting for memory headroom before service generation calls. Enable it when setup asks about automatic resource adjustment. |

Adaptive mode samples system CPU activity before each generation call. It uses up to half the estimated spare CPU capacity, rounded down with a minimum of one thread. Below 5% available memory it waits to start the next call, logs why, and resumes after three readings at or above 8%. Linux uses `/proc`, macOS uses Mach CPU counters and the system memory indicator, and Windows uses system performance and physical memory counters. Unavailable telemetry falls back to one CPU thread. The generation model remains loaded while waiting.

For GPU telemetry, adaptive mode supports a single Metal device on macOS and a single CUDA device that matches `nvidia-smi`. Apple Silicon's unified memory is handled by the host memory check. On x86 CUDA systems, the driver-reported free framebuffer memory is an additional signal. If GPU utilization reaches 85% or free framebuffer memory falls below 512 MiB, Eve waits briefly and samples again. Sustained pressure reduces layer offload to at most four layers and at most half of a positive configured limit. Three quiet readings spaced at least ten seconds apart restore the configured budget. A change reloads only the generation model between calls.

With incomplete GPU telemetry, adaptive mode keeps the explicit layer setting or limits automatic offload to eight layers. If the policy already reduced offload under pressure, it keeps that reduction until it can confirm recovery.

These settings apply to local generation, including extraction and reconciliation. Embeddings use their existing settings. The generation context and output budget stay the same. The settings control inference parameters and do not impose hard quotas on total CPU, GPU utilization, or RAM.

The integration selection is the desired state. Running `setup` again adds hooks for selected clients and removes Eve hooks from deselected clients while preserving unrelated settings. `eve setup hooks` applies the saved selection without running the interactive setup again.

For Pi, setup installs the bundled extension at `$PI_CODING_AGENT_DIR/extensions/eve/index.js` when that variable is nonempty, otherwise at `~/.pi/agent/extensions/eve/index.js`. The variable is evaluated when setup, status, or uninstall runs; use the same directory for each. Pi treats `~username` as a literal relative path, not a home directory; relative paths depend on the working directory, so prefer an absolute path. Local `file://` URLs are supported; unusual URL normalization can differ from Pi. A per-invocation Pi `--agent-dir` may select a different directory and must be configured separately. Restart Pi to load the extension. A legacy `extensions/eve.js` is not migrated or removed and may also be loaded by Pi; resolve it manually if needed. Existing files are accepted or removed only when regular, non-symlink files with exactly the bundled contents. Different versions or custom files cause a conflict, including on deselection or uninstall; resolve them manually before retrying (there is no automatic upgrade). Setup and status also report a conflict for `eve/index.ts` (including symlinks) or a manifest with a nonempty `pi.extensions` array: Pi prioritizes these over `index.js`. This manifest check is conservative even if its entries do not exist yet. Uninstall removes only the matching `index.js` and leaves competing entrypoints and unrelated files untouched. Exclusive creation prevents overwriting an existing final path, but comparison and removal have TOCTOU races, parent directories are trusted, and concurrent modification is not protected. A failed write may leave a partial file requiring manual cleanup.

`SessionStart` loads up to six of the newest active project-scoped memories, bounded to 6,000 characters, without starting the embedding model. Global memories and memories from other projects are not included in this base context. For command-hook clients, `UserPromptSubmit` handles prompt-specific semantic and lexical recall, omitting exact records already injected during the same session. The audit marks them as `already_present`. `PreCompact` clears the session's injected-record set so relevant knowledge can be recalled again after context compaction.

For Pi, recall is attempted for normal user prompts that start an agent run. Steering and follow-up messages queued during a run may not receive prompt-specific recall; Eve does not change Pi's queue or add a separate recall path for them. Recall is best effort. See `internal/integrations/pi/README.md` for the extension's other boundaries.

`ingest` processes a supported file or recursively traverses a directory for `.md`, `.rst`, and `.txt` files as global knowledge by default. Hidden and ignored files are not treated specially; empty files, unsupported extensions, and files larger than 40 MiB are skipped. It can also process a phrase or note directly with `--text`. A stable `--title` identifies a manual source: changed text with the same title and project creates a new source version and retires that source's earlier extracted records. Without `--title`, different text creates a separate source. Pass `--project <name>` to restrict extracted knowledge to that project. Files, manual text, and session digests all use the same extraction, evidence validation, reconciliation, embedding, and persistence pipeline. `eve uninstall` removes the executable, service startup registration, and Eve integrations from supported clients while preserving the database, downloaded models, logs, and unrelated hook configuration. Pass `--purge` to remove all local Eve data too.

### Integration boundaries

The local bearer token authenticates clients to Eve, not Eve to clients. A local process that binds Eve's loopback port first can impersonate the service and receive the token and request data. This limitation is shared by Eve clients; the current protocol is intended for a trusted local environment.

Bootstrap, recall, and end-of-session capture use the same project resolution. Send `project` on each event that needs an explicit scope. Otherwise Eve uses the basename of `cwd`, with `unknown` as the fallback for an empty value, the filesystem root, or `.`.

Codex transcript normalization supports conversational `response_item` messages with user or assistant roles and text blocks, as observed with Codex 0.178.0; genuine repetitions are preserved. Legacy `event_msg.user_message` and `event_msg.agent_message` rows and duplicate `item_completed` events are not captured as messages. Each legacy type produces at most one content-free diagnostic per capture; a transcript with only legacy messages fails as unsupported and is not digested. Other protocol versions are unverified. Tool-only rows do not contribute to source chronology. Extraction can recover a decision from a partial proposal only after reviewing the complete proposal and reply within a bounded input and grounding the result. Brief acknowledgments can be recovered through that review, but questions, explicit alternatives and oversized context are conservatively excluded, so valid acceptances can still be missed. When grounding is enabled, records whose complete evidence exceeds its input budget are rejected rather than retained unverified.

Runtime context filtering removes only complete recognized wrappers at the beginning of a user message, including Codex AGENTS.md headings. Tags elsewhere and incomplete wrappers are preserved. A literal message that starts with a complete standalone wrapper is indistinguishable from injected context and may be removed; injected context elsewhere is preserved.

`internal/eveclient` exposes provider-neutral Bootstrap, Recall, Reset, Digest and SubmitSnapshot operations over the local HTTP API; context results are plain text, not native hook envelopes. The static integration catalog permits different installers, optional command adapters and transcript readers; adding an integration requires recompilation. Claude and Codex share the JSON command adapter in `internal/hook`. `internal/memory` exposes structured `Bootstrap` and `Recall` results and a `ResetContext` operation. Callers supply a `memory.ContextRequest` and an explicit `RecallPolicy`; `internal/httpapi` selects the CLI or hook policy and formats the response. A truncated bootstrap entry carries its identity and bounded title and content fields with a partial indicator; truncated records are not marked as fully injected. A future integration can also supply a `conversation.Conversation` snapshot through `EnqueueConversation`. The caller supplies a stable conversation ID, source session ID, origin, content hash, project and source chronology, plus user/assistant messages with timestamps where available. Within each provider, conversation IDs key source versioning. The provider and native session ID together identify context deduplication, session inspection, and forgetting. The queue owns a copy of the snapshot. Claude and Codex transcripts are read and normalized on the service side before enqueueing; the worker does not reopen them. Capture accepts regular files only, streams and hashes at most 128 MiB of raw transcript with an 8 MiB per-line limit, and allows at most two concurrent reads. Captures for the same provider session are serialized through enqueueing; normalized snapshots are limited to 8 MiB each and the default queue holds 32. The single worker processes snapshots in enqueue order; future integrations must serialize capture and enqueue for each conversation and submit versions in their intended order. Edits, truncation and reordered messages are supported; timestamps do not determine version order. Capture and queue failures are logged and returned to the hook. Digest hooks allow ten seconds for the request and report transport failures; a timeout leaves the queue outcome uncertain. The in-memory queue does not guarantee delivery across service restarts. Hook-specific output stays in `internal/hook`.

For direct capture, `POST /digest/snapshot` uses the same bearer token as the other local endpoints and accepts one JSON object (unknown fields and trailing values are rejected):

```json
{"id":"conversation-1","session_id":"native-session-1","origin":"my-integration","project":"eve","content_hash":"stable-content-hash","source_time":"2025-01-01T12:00:00Z","messages":[{"role":"user","text":"Remember this","timestamp":"2025-01-01T12:00:00Z"},{"role":"assistant","text":"Understood"}]}
```

`id`, `session_id`, `origin`, `content_hash` and RFC3339 `source_time` are required; `project` and message `timestamp` are optional. An omitted `messages` field represents an empty snapshot; if present it must be an array, not null. Roles are `user` or `assistant`. Strings must be valid Unicode; identity fields (`id`, `session_id`, `origin`, `project`, `content_hash`) cannot contain NUL. Supply stable conversation IDs and content hashes, and meaningful source chronology; keep native session identity stable within each origin. Serialize submissions for a conversation in intended version order, including file captures: concurrent request arrival is not a version order, and timestamps do not order versions. The API limits JSON requests to 16 MiB, normalized snapshots to 8 MiB, and concurrent snapshot requests to two; overload/queue failure returns 503, malformed or invalid input 400, oversized request 413, cancellation 408. Acceptance resets session context and queues an owned copy; queue failure may still reset context. A successful response is `{"queued":true}`, not durable delivery. `/digest` continues to accept transcript paths. A file capture without a session ID temporarily blocks other captures for its origin while its fallback identity is determined. File admission is bounded even while waiting for this gate. Eve's HTTP server limits request reading to 30 seconds, including the body; other hosts of the handler must enforce a body-read deadline too.

## Models and local data

By default, setup downloads the following embedding GGUF model to the application data directory and verifies its SHA-256 hash:

- Qwen3-Embedding-0.6B Q8_0 for multilingual embeddings (about 639 MB).

Setup recommends this model as its default preset. A custom `hf://` or `https://` GGUF URI can be entered instead. Eve verifies that the file is GGUF, loads it in embedding mode, generates test vectors, and checks their dimensions and numeric values before saving the choice. The known Qwen preset uses its published SHA-256, `last` pooling, and its retrieval query instruction. For a custom model, Eve uses the pooling declared by the model, applies no query instruction, and pins the downloaded file's SHA-256 for subsequent starts.

Qwen3-Embedding supports more than 100 languages. Eve uses an English retrieval instruction for queries and requires `last` pooling, as specified by the official GGUF. Its weights, the SQLite database, embeddings, and recall processing stay local. Sessions are processed locally in overlapping windows, with message references validated per window and candidates merged in Go. Eve reviews conflicting facts using later evidence and sends all surviving session candidates to embedding and reconciliation. After extraction, the configured generator reconciles semantically close records from earlier sources. Confirmed newer states supersede older ones, while ambiguous or complementary records remain active. Superseded records are retained for audit but excluded from recall.

Eve preserves each normalized source version in the same SQLite database: the normalized messages with explicit roles, boundaries and timestamps for a session, the text of a supported file, or text supplied manually. Extracted memories reference their source version. Reprocessing unchanged content is idempotent; accepted changes create a new source version and retire the previous derived memories without deleting either the previous source or its extracted records. Raw sources are never included directly in search results.

SQLite is created as `memory.sqlite` in Eve's application data directory:

- macOS: `~/Library/Application Support/Eve/memory.sqlite`
- Linux: `$XDG_DATA_HOME/eve/memory.sqlite`, or `~/.local/share/eve/memory.sqlite` if `XDG_DATA_HOME` is not set.
- Windows: `%LOCALAPPDATA%\Eve\memory.sqlite`

The saved setup choices are stored as `config.json` in the platform data directory; the token and the `models/` and `logs/` directories are stored alongside it. Eve does not migrate the legacy `kb.sqlite`. When it detects embeddings from an earlier version in the Eve database, it rebuilds them from the stored documents before accepting queries. Persistence depends on the `knowledge.Repository` interface. SQLite is selected only in `cmd/eve/main.go`, so another adapter such as Supabase can replace it without changing the application service.

## Architecture

```text
SessionStart     -> provider hook -> bounded active project context -> session
UserPromptSubmit -> provider hook -> local embeddings + hybrid search -> context + SQLite recall audit
PreCompact       -> provider hook -> clear session deduplication state
SessionEnd       -> provider hook -> transcript snapshot and normalization -> digestion queue -> preserve source -> extraction -> embedding -> reconciliation -> SQLite
ingest           -> file or text -> preserve source -> extraction -> embedding -> reconciliation -> SQLite
```

The Go source follows the standard command-plus-internal-packages layout:

```text
cmd/eve                 executable composition
internal/api              local HTTP payloads
internal/httpapi          authenticated HTTP routes and transport adapters
internal/extraction       replaceable knowledge extraction
internal/reconciliation   replaceable cross-source knowledge reconciliation
internal/knowledge        persistence contract and domain types
internal/storage/sqlite   SQLite adapter and schema
internal/model            generation and embedding contracts, plus llama.cpp
internal/transcript       provider transcript capture and normalization
internal/conversation     client-independent conversation contract
internal/digest           extraction validation
internal/retrieval        similarity, lexical matching and ranking
internal/memory           session bootstrap, recall, and context tracking
internal/service          conversation digestion and knowledge ingestion
internal/agent            installation and operation contracts
internal/integrations     registered client adapters
internal/hook             JSON command hook adapter for Codex and Claude
internal/platform         operating-system integration
internal/settings         process-level constants
```

Generation, embedding, extraction, reconciliation and retrieval are injected independently. The shared llama.cpp runtime provides embeddings and knowledge generation regardless of source. Alternative generators, embedders, extractors, reconcilers, or database-native retrievers can replace one capability without implementing the others. Extracted records are classified as global or project-scoped. Reconciliation compares only compatible records in the same scope and project, uses source chronology rather than processing order, and commits source preservation, derived records, and supersession links atomically. Recall combines global knowledge with knowledge belonging to the current working-directory project, excludes other projects, and ignores superseded records and preserved raw sources.

The default retriever combines semantic similarity with field-aware BM25, gives titles more lexical weight, applies a small current-project boost, drops candidates that fall materially below the best result, and uses MMR to avoid redundant context. It may return fewer than four records when the remaining candidates are weak.
