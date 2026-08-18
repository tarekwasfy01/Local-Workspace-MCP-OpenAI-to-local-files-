# Local Workspace MCP + Secure MCP Tunnel — Go OneFile

Native Windows x64 GUI. The distributed program is a single EXE.

## Included in the EXE

- Local Workspace MCP HTTP server (`127.0.0.1:8765/mcp`)
- the supplied OpenAI `tunnel-client.exe` (extracted only to the current user's LocalAppData runtime cache when needed)
- application icon
- folder sharing / read-write permissions / command execution controls
- Secure MCP Tunnel startup and local `/ui` launcher

## First use

1. Start `LocalWorkspaceMCP-OneFile.exe`.
2. Add the folder(s) ChatGPT may access.
3. Click **Auto Detect**. The app checks:
   - `CONTROL_PLANE_TUNNEL_ID`
   - `CONTROL_PLANE_API_KEY`
   - fallback `OPENAI_API_KEY`
   - existing local tunnel-client profiles/config files for a `tunnel_...` id
4. If one of the values is missing, use the built-in buttons:
   - **OpenAI Tunnel Settings**
   - **Runtime API Keys**
   - **ChatGPT Plugins**
5. Paste any missing value once and click **Start MCP + Tunnel**.

The Runtime API key is stored encrypted with Windows DPAPI, tied to the current Windows account. It is not saved as clear text.

## Why browser login cannot fully replace the key

OpenAI Secure MCP Tunnel currently requires a `tunnel_id` and a Runtime API key for the long-running `tunnel-client` daemon. The web pages can use your normal browser login to create/manage these values, but the daemon still needs the Runtime API key. The app therefore automates discovery and secure local persistence instead of scraping browser sessions or cookies.

## Official setup pages

- Tunnels: https://platform.openai.com/settings/organization/tunnels
- Runtime API keys: https://platform.openai.com/settings/organization/api-keys
- ChatGPT Plugins: https://chatgpt.com/plugins
- Secure MCP Tunnel docs: https://developers.openai.com/api/docs/guides/secure-mcp-tunnels

## Local files created at runtime

- `%APPDATA%\LocalWorkspaceMCP\config.json` — non-secret settings + DPAPI ciphertext
- `%LOCALAPPDATA%\LocalWorkspaceMCP\runtime\tunnel-client.exe` — extracted embedded tunnel client
- `%LOCALAPPDATA%\LocalWorkspaceMCP\runtime\app.ico` — extracted embedded window icon

These runtime files are implementation caches; distribution still requires only the one EXE.

## Build

From a Windows Go prompt:

```bat
set GOOS=windows
set GOARCH=amd64
set CGO_ENABLED=0
go build -trimpath -ldflags "-H=windowsgui -s -w" -o dist\LocalWorkspaceMCP-OneFile.exe .
```

## Licenses

Local Workspace MCP source: MIT (see `LICENSE`).

The embedded OpenAI Secure MCP `tunnel-client` is from the user's supplied package. Upstream `openai/tunnel-client` is Apache License 2.0. Keep the upstream Apache-2.0 notice when redistributing the combined binary.
