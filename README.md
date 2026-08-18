# Local Workspace MCP GUI v0.2.0

A native Windows GUI written in Go. It exposes only explicitly selected folders through a localhost MCP server.
## Download

https://github.com/tarekwasfy01/Local-Workspace-MCP-OpenAI-to-local-files-/releases/download/LocalWorkspaceMCP/LocalWorkspaceMCP.exe

## Build

Double-click `Build.bat`. If you want to build and immediately launch the GUI, use `Build-and-Run.bat`. Later you can use `Run-GUI.bat`.

It uses only Go + Windows system APIs; no external GUI framework and no CGo are required. The result is created at:

`dist\LocalWorkspaceMCP.exe`

The source ZIP intentionally contains **no prebuilt EXE**.

## GUI workflow

1. Start `dist\LocalWorkspaceMCP.exe`.
2. Click **Add Folder...**.
3. Pick a folder with the native Windows folder picker.
4. Choose **Yes** for Read + Write or **No** for Read only.
5. Click **Start Server**.

You can remove folders or toggle Read/Write directly in the GUI. No PowerShell configuration script is needed.

## Non-freezing design

The Win32 message loop stays on the main OS thread and performs UI work only. Potentially blocking work runs outside that thread:

- HTTP/MCP server: background goroutines / Go `net/http`
- server start/stop/restart: background goroutines
- folder canonicalization and disk checks: background goroutines
- JSON configuration writes: background goroutines
- Explorer launch: background goroutine

Background work posts UI closures back to the Win32 message loop with a private `WM_APP` message. Active servers use an immutable configuration snapshot; changing folders/permissions triggers a graceful asynchronous restart. A generation counter prevents stale asynchronous configuration writes from becoming the final configuration.

## BOM fix

The GUI saves `config.json` as UTF-8 **without BOM**. `LoadConfig` also strips an old UTF-8 BOM, so the earlier `invalid character 'ï'` error is handled automatically.

## Security defaults

- Bind: `127.0.0.1:8765`
- MCP endpoint: `/mcp`
- Filesystem: no access until you add a folder
- Delete: OFF
- Command execution: OFF
- Backup before overwrite: ON
- Path traversal outside roots: rejected
- symlink/junction escape checks: enabled
- audit log: enabled

## ChatGPT

ChatGPT cannot directly connect to localhost. For a local/private MCP server, use OpenAI Secure MCP Tunnel and ChatGPT Developer Mode. See `docs\CHATGPT_SETUP.md`.
