# Connect the local server to ChatGPT

The GUI exposes a local MCP endpoint, normally:

`http://127.0.0.1:8765/mcp`

ChatGPT does not connect to localhost directly. OpenAI's documented path for a local/private MCP server is **Secure MCP Tunnel**.

Current setup flow (August 2026):

1. In ChatGPT, enable **Developer mode** under **Settings > Security and login**.
2. Open **Settings > Plugins**.
3. Create a developer-mode app / connection.
4. Choose **Tunnel** as the connection type and follow the Secure MCP Tunnel setup for the local endpoint.
5. Point the tunnel to `http://127.0.0.1:8765/mcp`.
6. Keep the Local Workspace MCP GUI running while using it.

Only folders shown in the GUI are available to MCP tools.

Official references:
- https://developers.openai.com/api/docs/guides/developer-mode
- https://developers.openai.com/api/docs/guides/secure-mcp-tunnels
