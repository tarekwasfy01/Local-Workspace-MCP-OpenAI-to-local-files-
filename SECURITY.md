# Security

Local Workspace MCP Turbo deliberately uses explicit filesystem roots and independent capability switches.

## Default exposure

- The MCP HTTP server listens on `127.0.0.1` by default.
- No filesystem root is shared until the user adds one.
- Delete is disabled by default.
- Command execution is disabled by default.
- Backups before overwrite are enabled by default.

Secure MCP Tunnel provides the remote transport while the private MCP listener remains local.

## Path containment

MCP filesystem tools use a configured root name plus a relative path. The implementation rejects absolute paths, drive-qualified paths and `..` traversal. Existing path components are canonicalized to reduce the risk of a junction/symlink escaping the allowed root.

This is an application-level boundary, not an OS sandbox. For a stronger boundary, use a dedicated Windows account, VM, or another operating-system isolation mechanism.

## Command execution

The following capabilities can execute local programs when **Run commands** is enabled:

- `run_command`
- persistent shell sessions
- `build_project`
- `run_tests`
- `parallel_checks`
- `apply_and_validate`
- `candidate_parallel_validate`

Commands inherit the privileges of the Windows user running the application. A validated working directory does not prevent the command itself from referencing other files on the machine. Leave command execution disabled when it is not needed.

## File writes

Write operations are restricted to read/write roots. Transactional batch editing and `apply_and_validate` attempt to restore modified files on failure when rollback is enabled. This reduces accidental partial edits but is not a substitute for source control.

Use Git for important workspaces.

## Multi-chat agent bus

The agent mailbox is stored under:

```text
<shared-root>/.mcp-agents/
```

It contains instructions and model-generated results. Treat these files as untrusted project inputs: a worker result is advice/data until the main agent or user validates and applies it.

The normal multi-chat mode does not scrape browser content. Workers explicitly read tasks and write their own results through MCP.

## Optional API agents

API agents are disabled by default. If enabled:

- API requests may send the task/shared context to the configured OpenAI model.
- The key is DPAPI-protected in normal GUI configuration.
- `OPENAI_API_KEY` can also be used from the process environment.
- Per-agent and aggregate output-token budgets limit accidental fan-out.
- API usage can incur separate charges.

Do not place secrets in an agent task unless the target API/model is permitted to receive them.

## Tunnel credentials

The Secure MCP tunnel uses a tunnel ID and a runtime API key. The runtime key entered in the GUI is stored protected with Windows DPAPI for the current Windows user.

Environment variables such as `CONTROL_PLANE_API_KEY` and `OPENAI_API_KEY` are inherited by the process and should be protected using normal Windows account/security practices.

## Temporary worktrees

`candidate_parallel_validate` creates temporary Git worktrees under the user's local application-data area and removes them after validation. It is designed not to alter the original workspace while comparing candidates. Unexpected process termination can leave temporary directories behind; they can be removed after verifying no useful work is stored there.

## Index/cache scope

The Turbo index keeps selected source text and hashes in process memory while the application runs. It does not intentionally persist a semantic code index to disk.

## API worker security

API workers never receive unrestricted filesystem paths. Their local function calls are routed through the same configured root/path validation and permission checks as MCP tools. Write/edit/build/test operations remain constrained to the selected root; `run_command` is exposed to API workers only when the global command-execution permission is enabled.

The Agent API key is protected with Windows DPAPI. If no separate Agent API key is configured, the server may try the already protected Secure MCP Tunnel runtime key as a convenience fallback. This does not grant new permissions to the key: if it lacks Responses API access, OpenAI will reject the model request and the server reports the error.
