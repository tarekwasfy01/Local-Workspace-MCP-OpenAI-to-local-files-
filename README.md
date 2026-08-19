# Local Workspace MCP Turbo

**One-file native Windows MCP workspace server with OpenAI Secure MCP Tunnel, Codex-style local acceleration, parallel build/test tooling, and a file-based multi-chat agent bus.**

Local Workspace MCP Turbo lets ChatGPT work with explicitly selected folders on a Windows PC. The local MCP endpoint stays on `127.0.0.1`; the embedded OpenAI `tunnel-client` can connect it through Secure MCP Tunnel.

## Highlights

### One-file Windows app

- Native Go / Win32 GUI
- Windows x64
- Single portable EXE
- Embedded application icon
- Embedded `tunnel-client.exe`
- No Python runtime
- No external GUI framework
- Credentials stored in the current Windows user profile
- Runtime keys protected with Windows DPAPI

### Secure MCP Tunnel

The GUI includes buttons for:

- **OpenAI Tunnel Settings**
- **Runtime API Keys**
- **ChatGPT Plugins**
- **Tunnel /ui**
- **Auto Detect** for locally available tunnel credentials

The MCP endpoint defaults to:

```text
http://127.0.0.1:8765/mcp
```

Current OpenAI Secure MCP Tunnel documentation:

https://developers.openai.com/api/docs/guides/secure-mcp-tunnels

### Turbo workspace engine

The server minimizes ChatGPT ↔ tunnel ↔ MCP roundtrips instead of relying on lots of tiny file operations.

- Parallel in-memory workspace index
- SHA-256 content hashes
- Windows directory change watcher
- Cached source text
- Lightweight source-symbol index
- Parallel file reads
- Batch file writes
- Transactional multi-file replacements
- Compound patch + build/test validation
- Workspace sessions and change deltas
- Compact Git status/diff
- Persistent hidden command shells
- Structured compiler diagnostics
- Parallel validation commands
- Likely-affected test discovery
- GZIP HTTP responses when supported by the client
- Large MCP request support for batched edits

## High-speed MCP tools

Important tools include:

```text
workspace_index
smart_search
project_search_and_read
read_files
write_files
replace_many
apply_patch_set
batch_tools
find_symbol
read_symbol
find_references
get_context
workspace_session_open
workspace_changes_since
project_snapshot
git_status_diff
build_project
run_tests
build_fix_context
parallel_checks
shell_session_start
shell_session_exec
shell_session_stop
apply_and_validate
affected_tests
candidate_parallel_validate
```

### Example: one context request instead of many reads

```text
get_context(
  root="MyProject",
  symbol="PredictionProvider"
)
```

The result can include matching definitions, only the relevant source slices, references, related files, and likely related tests.

### Example: patch + validation in one MCP roundtrip

```text
apply_and_validate(
  root="MyProject",
  path=".",
  operations=[...],
  include_tests=true,
  rollback_on_failure=true
)
```

The server can apply the edits, build/test locally, return structured failures, and roll the changed files back if validation fails.

## Parallel candidate validation

`candidate_parallel_validate` can compare up to eight explicit patch candidates in isolated temporary Git worktrees.

Each candidate is applied to its own worktree and validation commands are executed concurrently with Go goroutines. The original project is not changed during the comparison. A successful candidate with the lowest warning count is recommended.

Git must be installed and the selected project must be a Git repository for this feature.

## Multi-chat agent bus

Local Workspace MCP Turbo can use several normal ChatGPT chats as cooperative workers **without scraping or extracting anything from the ChatGPT web UI**.

Workers communicate only through MCP and temporary files inside the selected project:

```text
.mcp-agents/
└── jobs/
    └── job_xxxxx/
        ├── manifest.json
        ├── shared-context.txt
        ├── WORKER-INSTRUCTION.txt
        ├── task-001-task.txt
        ├── task-001-result.txt
        ├── task-002-task.txt
        ├── task-002-result.txt
        └── merged.txt
```

Available agent-bus tools:

```text
coding_job_create
agent_job_create
agent_jobs_list
agent_task_claim
agent_task_heartbeat
agent_task_submit
agent_job_status
agent_job_results
```

### Fast workflow with multiple ChatGPT chats

In the main chat, create a job:

```text
coding_job_create(
  root="MyProject",
  project_path=".",
  goal="Add a new prediction provider everywhere it is relevant",
  workers=4
)
```

The server automatically creates specialized tasks such as:

1. Source scout
2. Implementation architect
3. Tests and build
4. Reviewer and risk

For larger jobs it can also add performance, integration, compatibility, and acceptance-review workers.

Open additional normal ChatGPT chats and tell each worker:

```text
@LocalMCPServer
Use agent_jobs_list, claim the next free task with agent_task_claim,
complete only that task, and save the result with agent_task_submit.
```

The claim is atomic, so multiple workers do not intentionally take the same pending task. A heartbeat mechanism can release stale claims later.

Back in the main chat:

```text
agent_job_results(root="MyProject", job_id="job_...", merge=true)
```

The main chat receives the results through MCP and can continue with implementation or review.

The GUI's **Open Worker Chats** button opens the configured number of normal ChatGPT tabs and copies a worker instruction to the clipboard. It does not control, scrape, or automatically submit the browser UI.

## Optional API subagents

API subagents are an optional second worker backend and are **disabled by default**.

When enabled, the server can run independent OpenAI Responses API requests concurrently:

```text
api_agents_parallel
api_agents_run_job
```

They use the same file-based job format as the normal ChatGPT workers. This means a job can be handled by normal chats today and API workers later without changing the project mailbox format.

Configuration options include:

- API agents enabled/disabled
- encrypted API key
- model
- maximum concurrent agents
- output-token limit per agent
- total output-token budget

The default API model is `gpt-5.6-luna` because it is intended for high-volume, cost-sensitive workloads. API use is separate from a ChatGPT subscription and may incur API charges.

OpenAI API quickstart:

https://platform.openai.com/docs/quickstart/make-your-first-api-request

## Local concurrency

Go goroutines are used for work that can run independently, including:

- indexing source files
- reading many files
- batch operations
- validation commands
- candidate worktrees
- API workers

The configured concurrency limit prevents an accidental unbounded process/thread fan-out.

## Project/build intelligence

The server can auto-detect common project types and suggest build/test commands for:

- .NET / C# solutions and projects
- Go
- Node
- Rust
- CMake projects

Build output is parsed into compact structured diagnostics where possible instead of always returning the full console log.

The source-symbol index is intentionally lightweight and fast. It is **not a full Roslyn, LSP, or compiler semantic model**. `find_symbol`, `read_symbol`, `find_references`, and `get_context` are optimized context-reduction tools rather than a replacement for an IDE language server.

## Quick start

1. Run `LocalWorkspaceMCP-Turbo-OneFile.exe`.
2. Click **Add Folder...** and choose the project/workspace ChatGPT may access.
3. Choose read-only or read/write access.
4. Enable **Run commands** only if you want ChatGPT to build/test/run commands locally.
5. Use **Auto Detect** for existing tunnel credentials, or open the provided OpenAI Tunnel Settings / Runtime API Keys buttons and enter them once.
6. Click **Start MCP + Tunnel**.
7. Open **ChatGPT Plugins**, create/select a developer-mode connection using **Tunnel**, and select the tunnel.
8. Use the MCP tools from ChatGPT.

The runtime tunnel credential is saved encrypted with Windows DPAPI for the current Windows user.

## Permissions

Permissions are intentionally separate:

- Read files
- Create/edit files
- Copy/move/rename
- Delete files — high risk, off by default
- Run commands — high risk, off by default
- Backup before overwrite

`run_command`, persistent shells, builds, tests, and worktree validation run with the permissions of the Windows account that started the application. They are not OS sandboxes.

## Configuration

The installed one-file app stores its mutable configuration in the current user's application data directory rather than beside the EXE.

Typical settings include:

```json
{
  "listen": "127.0.0.1:8765",
  "mcp_path": "/mcp",
  "turbo": {
    "enabled": true,
    "max_index_file_bytes": 2097152,
    "max_index_total_bytes": 268435456,
    "max_batch_operations": 32,
    "max_parallelism": 12
  },
  "agents": {
    "enable_api_agents": false,
    "model": "gpt-5.6-luna",
    "max_agents": 4,
    "max_output_tokens": 4000,
    "max_total_output_tokens": 16000
  }
}
```

Secrets are not stored in plaintext in normal GUI configuration.

## Build from source

Requirements:

- Go
- Windows x64 target

Build the one-file release:

```bat
Build-OneFile.bat
```

or manually:

```powershell
$env:GOOS='windows'
$env:GOARCH='amd64'
$env:CGO_ENABLED='0'
go test ./...
go vet ./...
go build -trimpath -ldflags "-H=windowsgui -s -w" -o dist\LocalWorkspaceMCP-Turbo-OneFile.exe .
```

The embedded tunnel client, icon and license resources are compiled into the resulting EXE.

## Security notes

See [SECURITY.md](SECURITY.md).

Important defaults:

- localhost only
- no shared roots until explicitly added
- delete off
- command execution off
- overwrite backups on
- path traversal rejected
- junction/symlink containment checks
- audit log
- DPAPI-protected secrets

## License

See `LICENSE` and `licenses/THIRD-PARTY-NOTICES.txt`.

The application includes bundled third-party components; their license texts/notices are included in the source and embedded release resources.

## Disclaimer

Local Workspace MCP Turbo is an independent project and is not an official OpenAI product.

## One-click ChatGPT worker WebViews

The Windows GUI now includes **Create Workers**. One click opens the configured number of visible Microsoft Edge WebView2 worker windows. Each window uses the same persistent WebView2 profile, so after the first normal ChatGPT sign-in the session can be reused.

Each worker window automatically waits for the ChatGPT composer, inserts the Agent Bus bootstrap prompt and clicks Send once. The injected script does **not** read assistant messages or export ChatGPT output; worker results still travel only through the MCP Agent Bus files/tools.

The bootstrap prompt tells the worker to call `agent_worker_start`, which automatically finds the newest job with a pending task and atomically claims exactly one task. The worker completes it and returns its result through `agent_task_submit`.

The DOM selectors are intentionally defensive but ChatGPT UI markup can change. If the composer/send controls change in the future, update `worker_webview_windows.go`. If WebView2 cannot be created, the launcher falls back to opening a normal visible ChatGPT browser window and puts the worker instruction on the clipboard.

The build script resolves `github.com/jchv/go-webview2@master`; therefore the first source build needs Internet access for Go module resolution. The WebView2 binding is pure Go and uses the Microsoft Edge WebView2 Runtime on Windows.

## Agent Bus v2.2: automatic main-chat orchestration

The server embeds `AGENT-BUS-INSTRUCTIONS.txt` and publishes it as `mcp://local-workspace/AGENT-BUS-INSTRUCTIONS.txt`. MCP initialization returns the same bootstrap as server instructions, and the first root-list call also carries it. This teaches the main ChatGPT the worker protocol automatically.

Main-chat high-level tools:

- `agent_bus_bootstrap`
- `agent_workers_launch`
- `agent_workers_status`
- `agent_workers_collect`

`agent_workers_launch` can use `api`, `webview`, or `hybrid` workers. API workers run through the Responses API without ChatGPT WebView login and can use controlled local workspace search/read/write/replace/build/test tools. WebView workers remain available as the ChatGPT-session fallback. Hybrid prefers enabled API workers and falls back to WebView.

### Worker launch defaults

The default worker backend is now **WebView** with **2 workers**. Worker windows are started with an 8-second stagger to avoid short request bursts. If WebView2 initialization fails, the launcher no longer fails silently: it opens a normal visible ChatGPT browser window and copies the worker bootstrap prompt to the clipboard. API workers remain opt-in.

## Automatic worker orchestration (v2.3)

The preferred main-chat fast path is now `coding_parallel_start`. For a non-trivial coding request with independent concerns, the MCP tool description and bootstrap instruct the main ChatGPT to use this automatically even when the user never mentions workers.

`coding_parallel_start` creates the file-based coding job and launches its workers in one MCP round-trip. The default is two workers to reduce short request bursts. Repeated launches of the same job are suppressed for 90 seconds unless `force=true` is explicitly requested through `agent_workers_launch`.

WebView workers receive the exact `job_id` in their bootstrap prompt and call `agent_worker_start(root, job_id)`, preventing them from accidentally claiming work from another concurrent job. Invalid/missing worker backend configuration falls back to `webview`.


## MCP root discovery reliability

Version 2.3.2 fixes a GUI-runtime initialization bug that could panic on the first `list_allowed_roots` call and surface in ChatGPT only as an internal `ExceptionGroup`. The GUI now constructs the MCP server through `NewServer`, root discovery is intentionally stateless/minimal, agent launch maps are initialized defensively, and `Test-Server.bat` verifies the full Turbo/Agent tool count plus a real `list_allowed_roots` call before reconnecting ChatGPT.


## Worker WebView app mention

WebView workers activate the connected `LocalMCPServer` app through ChatGPT's visible `@` app picker before sending the worker bootstrap. The launcher types `@LocalMCPServer`, selects the matching visible app suggestion, then appends the worker instruction. If the app suggestion is unavailable, the launcher does not send a plain-text fallback.


## Always Workers + embedded worker views (v2.4.0)

- **ChatGPT Login** opens one large standalone WebView2 window using the exact persistent profile used by workers. Sign in once; all embedded workers reuse that session.
- **Always Workers:** every code/project change, including follow-up edits and fixes, must go through `coding_parallel_start`. The main chat only monitors, collects and validates; it never implements, integrates or patches user-project code directly.
- Worker tasks are atomically preassigned before launch, so each WebView owns a different `task_id` and unique `worker_id`.
- Normal worker WebViews are compact and embedded side-by-side in the bottom of the main GUI, temporarily replacing the Activity log area.
- A worker view closes automatically after its successful `agent_task_submit`; when the last worker closes, the Activity log returns.
- MCP command/build/test/Git/shell/tunnel helper processes are started with hidden Windows console flags, so `cmd.exe` windows do not flash during normal MCP use.
- WebView workers are atomically preassigned unique worker IDs and different task IDs before their windows open.
- `agent_worker_start` now officially accepts `job_id` in its MCP schema and returns the preassigned task for that worker.
- While any worker task is pending/working, the main-chat contract is orchestration-only: do not duplicate implementation. `agent_workers_collect` defers partial collection until workers finish.
- Automatic coding tasks now ask workers to make concrete, non-overlapping implementation/test/integration changes instead of returning advisory analysis only.
