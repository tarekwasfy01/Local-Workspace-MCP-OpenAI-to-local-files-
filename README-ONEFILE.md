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
