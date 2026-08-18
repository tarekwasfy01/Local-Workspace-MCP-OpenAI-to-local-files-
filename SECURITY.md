# Security notes

Local Workspace MCP deliberately uses a narrow allowlist model.

## Defaults

- Listens on `127.0.0.1` only.
- No roots are configured in the shipped `config.json`.
- Delete is disabled.
- Command execution is disabled.
- File overwrite backups are enabled.

## Path containment

Tools accept a configured root name plus a relative path. The server rejects absolute paths, drive-qualified paths, and `..` traversal. It also resolves the longest existing path prefix via the operating system before accepting a target, which is intended to prevent symlinks/junctions inside a root from redirecting operations outside it.

No user-space path check is a substitute for OS account isolation. Use a dedicated Windows account or VM if you need a stronger trust boundary.

## Command execution

`run_command` is not sandboxed. The shell inherits the permissions of the Windows account running the server. Working-directory validation does not prevent a command from referencing files elsewhere on the PC. Leave this permission disabled unless you understand that trade-off.

## Network exposure

The default localhost binding is intentional. Do not bind this server to `0.0.0.0` and expose it publicly without adding proper authentication, TLS, and authorization controls. Prefer a private tunnel mechanism designed for MCP.
