# TideRT CLI (`tide`)

Ultra-fast, low-memory (`~4-10 MB` RSS, `< 3 ms` cold start) official TideRT terminal client, `tide dev` local stack supervisor, **`Tide Build` (`tide build`)** interactive agent-builder & coding studio, and universal `tide chat <agent>` launcher built in **Rust (`ratatui` + `crossterm` + `tokio`)**.

`tide` replaces the legacy Go CLI (`clients/cli`) with a single native binary that starts the full local TideRT stack (`tide dev`), opens the pre-installed **Tide Build** agent-builder & coding studio (`tide build`), launches any TideRT YAML application (`tide chat <agent>` or `tide ./app.yaml`), hot-reloads manifests on save (`tide watch ./app.yaml`), and dynamically adapts its terminal interface to the opened application manifest.

## Architecture and Guarantees

- **Manifest-Driven Adaptive Interface**:
  - **Coding Studio Mode** (when `workspace: true` or `workdir_mode != none`, such as Nzela Code `agents/tidecode/app.yaml`): unlocks fuzzy `@file` mentions, `Ctrl+P` file finder with `$EDITOR` integration, `!command` zero-token local shell execution, `Plan -> Build -> Review` mode cycling, inline unified diffs with file history and git commit, `/rewind` turn forking, and workspace `/cd` navigation.
  - **Pure Chat / RAG / Assistant Mode** (when `workspace: false` or `workdir_mode: none`): presents a distraction-free conversational workspace tailored to the manifest's `greeting`, `placeholder`, `quick_prompts` (`Alt+1..9` / `/1..9`), `features.show_work`, knowledge bases (`/kb`), interactive MCP tool screens (`/screens`), and agent docs (`/docs`).
- **Hybrid Inline Viewport + Native Scrollback (`Viewport::Inline` + `insert_before`)**: Finished turns and `!command` outputs flush permanently into your terminal's native scrollback buffer so OS mouse text selection, scroll wheel, `tmux` copy-mode, and terminal search work natively without locking your terminal inside an `alt-screen` buffer.
- **Zero "Infinite Keys" Escape Bug by Design**:
  1. **Zero mouse motion tracking (`?1003h` disabled)**: eliminates SGR mouse flood on `stdin`.
  2. **`EscapeBurstFilter` state machine**: drops Kitty `KeyEventKind::Release` frames and absorbs split/unsplit CSI/OSC/SS3 bursts (`\x1b[<35;80;20M`, `110;1:3u`, `\x1b]11;rgb:...`) across fragmented PTY reads.
  3. **Startup `stdin` drain**: clears CPR cursor replies before mounting the composer.
  4. **Decoupled `stdin` stream + 30 FPS coalesced SSE rendering**: heavy token/diff streaming never starves keyboard reads.
  5. **Synchronous RAII `TerminalGuard`**: `Drop` + panic hook + `SIGINT` always restore TTY modes cleanly.

## Complete TideRT `/v1` Coverage

- **7 Interactive Cards**:
  - `ToolApproval` (with risk guard badge, arguments preview, `Allow once`, `Always allow`, `Deny`)
  - `Question` (single-select, array multi-select with `min_select`/`max_select` validation, and custom response)
  - `Form` (multi-field typed forms supporting `text`, `textarea`, `number`, `boolean`, `select`, `multiselect`, and masked `secret` fields)
  - `Secret` (masked input sealed via `{"secret": "..."}` so raw credentials never enter conversation history)
  - `Connector` (browser OAuth launch with loopback `127.0.0.1` callback, `#464` cookie-seeded MCP OAuth, and local `gh auth token` auto-connect)
  - `PlanReview` (approve, edit in `$EDITOR`, or request changes across plan revisions)
  - `ModeSwitch` (agent-requested mode transitions)
- **Sub-Agent Orchestration**: handles `child_approvals` directly on `{conversation}~{run_id}`, inspects live sub-agent transcripts, and sends mid-run steering messages (`POST /v1/conversations/{id}~{run}/messages`).
- **Knowledge, Screens, Replay, Docs, Voice, and Identity**:
  - Knowledge bases (`/kb`): browse bases, search chunks, upload files, ingest text, and delete documents.
  - Interactive MCP tool screens (`/screens`): inspect HTML/JSON screen payloads and dispatch `POST .../screens/{call}` actions.
  - Deterministic & live replay (`/replay`), agent documentation (`/docs`), and audio file transcription (`/voice <path>`).
  - Nzela ID OAuth 2.0 PKCE login (`tidecode login --nzela`) and gateway `account-session` syncing (`PUT/DELETE /v1/users/{user}/account-session`).

## CLI Subcommands

```bash
# Start tided + tide-gateway + signed-in Gateway Dashboard on 127.0.0.1
tide dev
tide dev --no-open --print-link
tide dev --local-model 127.0.0.1:8081

# Launch Tide Build (pre-installed agent-builder & coding studio)
tide build
tide build "Create a customer support RAG agent with Postgres"
tide build ./my-agent
tide

# Run any installed or local TideRT agent
tide chat <agent-id>
tide ./path/to/app.yaml
tide ./my-app-dir "Explain the architecture"

# Hot-reload agent development mode (watches app.yaml and companion skills)
tide watch ./path/to/app.yaml

# Scaffold a new TideRT YAML application (coding | assistant | rag)
tide init ./my-agent --template coding

# Application lifecycle & diagnostics
tide list --all
tide install ./app.yaml
tide uninstall <app-id> --purge
tide enable <app-id>
tide disable <app-id>
tide byok <app-id> on
tide app-info <app-id>
tide app-status <app-id>
tide app-reload <app-id>
tide lint ./app.yaml

# Secrets, sessions, MCP servers, knowledge bases, daemon, auth & upgrades
tide secret list <app-id>
tide secret set <app-id> <KEY>
tide secret get <app-id> <KEY>
tide secret delete <app-id> <KEY>
tide sessions <app-id>
tide mcp list
tide mcp connect <connector-id>
tide kb list
tide daemon start
tide daemon status
tide daemon-stats
tide status
tide doctor
tide version
tide upgrade --check
tide login --browser
tide login --token <token>
tide logout
tide whoami
tide profile --name "Paul"
tide usage --plans

# Stateless /v1 agent invocation, functions, discovery, skills & files
tide invoke <agent-id> '{"query":"hello"}'
tide call <agent-id> <function-name> '{"arg":1}'
tide lookup code.nzela.dev
tide llms <agent-id>
tide skill <agent-id> <skill-name>
tide download <sha256-hash> -o ./artifact.bin

# Non-interactive Unix pipe / CI mode
git diff | tide -p "Audit this diff for regressions"
```

## Keyboard Shortcuts and Slash Commands

| Shortcut / Command | Action |
| :--- | :--- |
| `Alt+1..9` / `/1..9` | Trigger manifest `quick_prompts` |
| `/apps` | Browse and switch live between deployed `/v1` agents and installed `app.yaml` apps |
| `Shift+Tab` / `/mode [m]` | Cycle or select mode (`Plan -> Build -> Review`) on multi-mode apps |
| `Ctrl+P` / `/files [q]` | Fuzzy workspace file finder, line-numbered code viewer, `$EDITOR` edit, `@mention` & attach |
| `/cd [dir]` | Interactive workspace directory browser (`[git]` badges) or direct directory switch (`git-init` via `i`) |
| `Ctrl+S` / `/sessions [q]` | 3-section `RUNNING` / `UNREAD` / `IDLE` history (search `/`, rename `r`, fork `f`, export `e`, delete `d`) |
| `Alt+R` / `/rewind` | Rewind & edit-fork any earlier user turn (`POST /v1/conversations/{id}/fork` with `before_seq`) |
| `Ctrl+B` / `/bg` | Inspect background tasks & sub-agent runs, view sub-agent transcript (`Enter`), steer live (`s`), cancel (`x`) |
| `Ctrl+K` / `/connectors` | Manage `/v1` OAuth connectors and managed MCP servers (`Tab` switches tabs, `Enter` connects) |
| `/kb [query]` | Search, ingest, upload, and manage `/v1/kb` knowledge base documents |
| `/screens` | Inspect interactive MCP tool screens and send screen actions |
| `/replay` | Run deterministic (`d`) or live (`l`) conversation turn replay |
| `/docs` | Read agent markdown documentation served by `/v1/agents/{agent}/docs` |
| `/voice <audio-file>` | Transcribe audio via `/v1/agents/{agent}/transcribe` into the composer |
| `Ctrl+O` / `/trace` | Toggle expanded reasoning, tool output & unified diff trace |
| `Ctrl+T` / `/todos` | Inspect session goal & live task checklist |
| `@path` | Fuzzy autocomplete workspace files inline (coding apps) |
| `!<command>` | Run instant local shell command in `workdir` with zero LLM tokens (coding apps) |
| `/attach <path>` / `-a` | Upload & attach local files or images via `POST /v1/files` (`Alt+Backspace` removes staged attachment) |
| `/diff` | Inspect unified diffs & file history (`a`/`A` accept, `x`/`X` revert, `h` history, `c` git commit) |
| `/plan` | Browse implementation plan revisions (`v1`, `v2`, ...); approve, edit in `$EDITOR`, or request changes |
| `/queue` | Manage queued mid-turn messages (`Enter`/`i` inject immediately, `e` edit, `d` delete, `Alt+Up` pop) |
| `/context` / `/compact` | Visual `anytok` context breakdown & manual context compaction |
| `/usage` / `/whoami` | Inspect active `/v1/me` profile, plan catalog, token usage, and quota windows |
| `/skills` / `/snippets` | Create, edit in `$EDITOR`, insert, or delete reusable `/v1` user skills & prompt snippets |
| `/memory` / `/pin` / `/good` / `/bad` | Inspect working memory & pins, pin last response, or submit `/v1` message feedback |
| `/reload` | Trigger instant hot-reload of the active `app.yaml` on the local daemon |
| `/export [file]` | Export conversation transcript to Markdown |
| `/login` / `/nzela-key` / `/logout` | Authenticate via URL+token, Nzela ID browser PKCE, or Nzela API key `account-session` |
