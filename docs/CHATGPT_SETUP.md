# Connect Local Workspace MCP Turbo to ChatGPT

The application exposes the selected local folders through an MCP endpoint, normally:

```text
http://127.0.0.1:8765/mcp
```

Use OpenAI Secure MCP Tunnel for a private/local MCP server.

Official documentation:

https://developers.openai.com/api/docs/guides/secure-mcp-tunnels

## Setup

1. Start `LocalWorkspaceMCP-Turbo-OneFile.exe`.
2. Add the local folder(s) that ChatGPT may access.
3. Configure filesystem/command permissions.
4. In the **Secure MCP Tunnel** section, click **Auto Detect**.
5. If credentials are not already available locally, use **OpenAI Tunnel Settings** to create/select a tunnel and **Runtime API Keys** to create the runtime key required by `tunnel-client`.
6. Enter/save the values once and click **Start MCP + Tunnel**.
7. Click **Tunnel /ui** to inspect local tunnel health if needed.
8. Click **ChatGPT Plugins**. Create a developer-mode app/connection, choose **Tunnel**, then select the tunnel or provide its tunnel ID.

The application uses the current `tunnel-client` profile flow when supported:

```text
tunnel-client init --profile ... --tunnel-id ... --mcp-server-url ...
tunnel-client doctor --profile ... --explain
tunnel-client run --profile ...
```

A compatibility fallback is retained for older embedded tunnel-client CLI forms.

## Multi-chat worker mode

The main chat can create a worker job with `coding_job_create` or `agent_job_create`.

Each additional ChatGPT worker chat should use the same MCP connection and do this:

```text
1. agent_jobs_list
2. agent_task_claim
3. inspect/work on only the claimed task
4. agent_task_submit
```

Results are stored under `.mcp-agents/jobs/...` in the selected project and the main chat can collect them with `agent_job_results`.

The GUI can open multiple visible ChatGPT tabs and copy the worker instruction. It does not automatically submit prompts or read the browser DOM.
