# Local Workspace MCP Turbo — One-file Windows release

The release consists of one native Windows x64 executable:

```text
LocalWorkspaceMCP-Turbo-OneFile.exe
```

It contains:

- the Go/Win32 GUI
- the local MCP server
- the Turbo workspace/index engine
- file-based multi-chat agent bus
- optional Responses API worker support
- the Secure MCP `tunnel-client`
- application icon/resources
- bundled license notices

Mutable configuration is stored under the current Windows user's application-data directory. Runtime/API secrets entered in the GUI are protected using Windows DPAPI.

## Start

1. Run the EXE.
2. Add one or more allowed folders.
3. Configure permissions.
4. Use **Auto Detect** or enter Tunnel ID + Runtime API Key once.
5. Click **Start MCP + Tunnel**.
6. Use **ChatGPT Plugins** to connect the tunnel.

Default local MCP URL:

```text
http://127.0.0.1:8765/mcp
```

Default tunnel admin UI:

```text
http://127.0.0.1:8080/ui
```

OpenAI Secure MCP Tunnel documentation:

https://developers.openai.com/api/docs/guides/secure-mcp-tunnels

## One-click workers

The GUI button **ChatGPT Login** opens one large standalone WebView2 for first-time sign-in. Normal Agent Bus workers reuse that persistent profile but run as compact WebView2 tiles embedded side-by-side in the bottom worker area of the main GUI. Each worker is preassigned a unique task before its tile opens, inserts the complete Agent Bus bootstrap prompt, submits exactly one task result, and closes automatically after `agent_task_submit`. The main chat remains monitor/validator-only under the Always Workers contract. Console-subsystem helper processes used for MCP commands, builds/tests, Git, persistent shells and the tunnel are launched hidden so no extra CMD windows flash during normal operation.

The bootstrap calls `agent_worker_start`, which finds the newest job containing a free task and atomically claims exactly one task. Results are still exchanged only through the MCP Agent Bus (`agent_task_submit` / `.mcp-agents` files); the WebView launcher does not read assistant output.

Source builds resolve the pure-Go `github.com/jchv/go-webview2` package on first build and therefore require Internet access once. Windows must have the Microsoft Edge WebView2 Runtime available.

## Agent Bus bootstrap and MCP-driven worker launch (v2.2)

The MCP server now exposes the embedded resource:

```text
mcp://local-workspace/AGENT-BUS-INSTRUCTIONS.txt
```

Its contents are also returned as the MCP server `instructions` during initialization. The first `list_allowed_roots` call from a client additionally carries the bootstrap text, so the main ChatGPT can learn the orchestration flow without a long user prompt.

High-level orchestration tools:

```text
agent_bus_bootstrap
agent_workers_launch
agent_workers_status
agent_workers_collect
```

A normal main-chat flow is therefore:

```text
coding_job_create -> agent_workers_launch -> agent_workers_status -> agent_workers_collect -> final integration/validation
```

`agent_workers_launch` accepts `backend=api|webview|hybrid`. It invokes the same worker launch path as the GUI **Create Workers** button; the main ChatGPT does not need to click the GUI.

### Worker backends

- **API**: starts OpenAI Responses API workers directly. No ChatGPT browser/WebView login is needed. The workers receive controlled local workspace functions for search/read/write/replace/build/test and optional command execution according to the MCP permissions. API use is billed separately.
- **WebView**: starts visible ChatGPT WebView2 worker windows and automatically submits the worker bootstrap prompt. A normal ChatGPT login may be needed once; the persistent WebView2 profile is then reused.
- **Hybrid**: uses API workers when optional API agents are enabled and a usable key is available, otherwise WebView workers.

For API workers, the server looks for credentials in this order:

1. `OPENAI_API_KEY`
2. DPAPI-protected Agent API key
3. DPAPI-protected Secure MCP Tunnel runtime key (convenience fallback)

The third option only works when that key also has Responses API permission. A tunnel-only key can be valid for the tunnel while still being rejected for model API calls.

### Automatic main-chat worker use (v2.3)

The server exposes `coding_parallel_start` as the preferred high-level orchestration tool. It combines coding-job creation and worker launch in one MCP call and is described to the main ChatGPT as the automatic path for non-trivial, parallelizable coding tasks even when the user does not mention workers.

A 90-second per-job duplicate-launch guard prevents tool retries from opening multiple identical worker waves. WebView worker prompts include the exact job ID so each worker claims only from its intended job.
