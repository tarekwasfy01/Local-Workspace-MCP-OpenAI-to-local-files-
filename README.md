# Local Workspace MCP

A lightweight **one-file Windows MCP workspace server** with integrated **OpenAI Secure MCP Tunnel** support.

Local Workspace MCP lets ChatGPT securely access a folder on your Windows PC for development and file-management workflows without exposing the local MCP server directly to the internet.

## Features

- Native Windows GUI
- Single portable `.exe`
- Local MCP server with Streamable HTTP
- Integrated Secure MCP Tunnel client
- One-click start for MCP server + tunnel
- Select any local folder as the shared workspace
- Read and write files
- Create, copy, move and rename files and folders
- Optional file deletion
- Optional local command execution
- Automatic Tunnel ID / API key detection where available
- Secure credential storage using Windows DPAPI
- Direct buttons for OpenAI Tunnel settings and ChatGPT plugin/settings pages
- Local tunnel status access
- Embedded tunnel client
- Embedded application icon
- No separate Python installation required

## Quick Start

1. Download `LocalWorkspaceMCP-OneFile.exe`.
2. Start the application.
3. Select the folder you want to share with ChatGPT.
4. Open the **OpenAI Tunnel Settings** from the application.
5. Create or select a Secure MCP Tunnel.
6. Enter your Tunnel ID and Runtime API Key if they were not detected automatically.
7. Click **Start MCP + Tunnel**.
8. Add or select the tunnel in ChatGPT.
9. ChatGPT can now work inside the selected folder.

The local MCP endpoint uses:

```text
http://127.0.0.1:8765/mcp
