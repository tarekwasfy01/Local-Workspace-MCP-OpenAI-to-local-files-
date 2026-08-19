package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func schema(props map[string]any, required ...string) map[string]any {
	out := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

func rwAnnotations(readOnly, destructive bool) map[string]any {
	return map[string]any{
		"readOnlyHint":    readOnly,
		"destructiveHint": destructive,
		"idempotentHint":  readOnly,
		"openWorldHint":   false,
	}
}

func ToolDefinitions(cfg *Config) []map[string]any {
	rootProp := map[string]any{"type": "string", "description": "Configured root name returned by list_allowed_roots."}
	pathProp := map[string]any{"type": "string", "description": "Path relative to the selected root. Absolute paths and .. traversal are rejected."}
	tools := []map[string]any{
		{"name": "list_allowed_roots", "title": "List allowed roots", "description": "List the explicitly configured filesystem roots and whether each is read-only or read-write.", "inputSchema": schema(map[string]any{}), "outputSchema": schema(map[string]any{"roots": map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}, "mode": map[string]any{"type": "string", "enum": []string{"readonly", "readwrite"}}}, "required": []string{"name", "mode"}, "additionalProperties": false}}, "permissions": map[string]any{"type": "object", "properties": map[string]any{"read": map[string]any{"type": "boolean"}, "write": map[string]any{"type": "boolean"}, "copy_move": map[string]any{"type": "boolean"}, "delete": map[string]any{"type": "boolean"}, "run_commands": map[string]any{"type": "boolean"}}, "required": []string{"read", "write", "copy_move", "delete", "run_commands"}, "additionalProperties": false}}, "roots", "permissions"), "annotations": rwAnnotations(true, false)},
		{"name": "stat_path", "title": "Stat path", "description": "Read metadata for one file or directory inside an allowed root.", "inputSchema": schema(map[string]any{"root": rootProp, "path": pathProp}, "root", "path"), "annotations": rwAnnotations(true, false)},
		{"name": "list_directory", "title": "List directory", "description": "List entries in a directory inside an allowed root. Use this to inspect project structure before reading or editing files.", "inputSchema": schema(map[string]any{"root": rootProp, "path": pathProp, "recursive": map[string]any{"type": "boolean"}, "max_depth": map[string]any{"type": "integer", "minimum": 0, "maximum": 20}}, "root", "path"), "annotations": rwAnnotations(true, false)},
		{"name": "search_files", "title": "Search files", "description": "Search filenames/relative paths and optionally UTF-8 text contents inside an allowed root. Results are capped.", "inputSchema": schema(map[string]any{"root": rootProp, "path": pathProp, "query": map[string]any{"type": "string"}, "content_query": map[string]any{"type": "string"}, "max_results": map[string]any{"type": "integer", "minimum": 1, "maximum": 200}}, "root", "path", "query"), "annotations": rwAnnotations(true, false)},
		{"name": "read_file", "title": "Read file", "description": "Read a file inside an allowed root as UTF-8 text or base64. Reads are size-limited by server policy.", "inputSchema": schema(map[string]any{"root": rootProp, "path": pathProp, "encoding": map[string]any{"type": "string", "enum": []string{"text", "base64"}}, "offset": map[string]any{"type": "integer", "minimum": 0}, "limit_bytes": map[string]any{"type": "integer", "minimum": 1}}, "root", "path"), "annotations": rwAnnotations(true, false)},
		{"name": "create_directory", "title": "Create directory", "description": "Create a directory (including parents) inside a read-write root.", "inputSchema": schema(map[string]any{"root": rootProp, "path": pathProp}, "root", "path"), "annotations": rwAnnotations(false, false)},
		{"name": "write_file", "title": "Write file", "description": "Create or overwrite a UTF-8 text file inside a read-write root. Existing files require overwrite=true. Backups can be enabled in config.", "inputSchema": schema(map[string]any{"root": rootProp, "path": pathProp, "content": map[string]any{"type": "string"}, "overwrite": map[string]any{"type": "boolean"}}, "root", "path", "content"), "annotations": rwAnnotations(false, true)},
		{"name": "replace_text", "title": "Replace text", "description": "Replace exact text in a UTF-8 file inside a read-write root. Fails if old_text is absent. Backups can be enabled in config.", "inputSchema": schema(map[string]any{"root": rootProp, "path": pathProp, "old_text": map[string]any{"type": "string"}, "new_text": map[string]any{"type": "string"}, "replace_all": map[string]any{"type": "boolean"}}, "root", "path", "old_text", "new_text"), "annotations": rwAnnotations(false, true)},
		{"name": "copy_path", "title": "Copy file or directory", "description": "Copy a file or directory between allowed roots. Destination root must be read-write.", "inputSchema": schema(map[string]any{"source_root": rootProp, "source_path": pathProp, "dest_root": rootProp, "dest_path": pathProp, "overwrite": map[string]any{"type": "boolean"}}, "source_root", "source_path", "dest_root", "dest_path"), "annotations": rwAnnotations(false, false)},
		{"name": "move_path", "title": "Move file or directory", "description": "Move/rename a file or directory between allowed roots. This removes the source as part of the move and requires copy_move permission.", "inputSchema": schema(map[string]any{"source_root": rootProp, "source_path": pathProp, "dest_root": rootProp, "dest_path": pathProp, "overwrite": map[string]any{"type": "boolean"}}, "source_root", "source_path", "dest_root", "dest_path"), "annotations": rwAnnotations(false, true)},
		{"name": "delete_path", "title": "Delete file or directory", "description": "Delete a path only when the global delete permission is explicitly enabled. Disabled by default.", "inputSchema": schema(map[string]any{"root": rootProp, "path": pathProp, "recursive": map[string]any{"type": "boolean"}}, "root", "path"), "annotations": rwAnnotations(false, true)},
		{"name": "run_command", "title": "Run local command", "description": "Run a shell command with working directory inside an allowed root. HIGH RISK: shell commands are not sandboxed and can access outside roots. Disabled by default.", "inputSchema": schema(map[string]any{"root": rootProp, "working_directory": pathProp, "command": map[string]any{"type": "string"}, "timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 300}}, "root", "working_directory", "command"), "annotations": rwAnnotations(false, true)},
	}

	stringArray := map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	fileWriteItem := map[string]any{"type": "object", "properties": map[string]any{"path": pathProp, "content": map[string]any{"type": "string"}, "overwrite": map[string]any{"type": "boolean"}}, "required": []string{"path", "content"}, "additionalProperties": false}
	replaceItem := map[string]any{"type": "object", "properties": map[string]any{"path": pathProp, "old_text": map[string]any{"type": "string"}, "new_text": map[string]any{"type": "string"}, "replace_all": map[string]any{"type": "boolean"}}, "required": []string{"path", "old_text", "new_text"}, "additionalProperties": false}
	patchItem := map[string]any{"type": "object", "properties": map[string]any{"kind": map[string]any{"type": "string", "enum": []string{"write", "replace", "mkdir"}}, "path": pathProp, "content": map[string]any{"type": "string"}, "overwrite": map[string]any{"type": "boolean"}, "old_text": map[string]any{"type": "string"}, "new_text": map[string]any{"type": "string"}, "replace_all": map[string]any{"type": "boolean"}}, "required": []string{"kind", "path"}, "additionalProperties": false}
	taskItem := map[string]any{"type": "object", "properties": map[string]any{"title": map[string]any{"type": "string"}, "instructions": map[string]any{"type": "string"}}, "required": []string{"title", "instructions"}, "additionalProperties": false}
	apiTaskItem := map[string]any{"type": "object", "properties": map[string]any{"role": map[string]any{"type": "string"}, "prompt": map[string]any{"type": "string"}}, "required": []string{"prompt"}, "additionalProperties": false}
	callItem := map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}, "arguments": map[string]any{"type": "object"}}, "required": []string{"name"}, "additionalProperties": false}
	tools = append(tools,
		map[string]any{"name": "workspace_index", "title": "Build/refresh workspace index", "description": "Build or refresh the in-memory source index using parallel workers. The index caches hashes, searchable text and lightweight code symbols and is invalidated by filesystem change notifications.", "inputSchema": schema(map[string]any{"root": rootProp, "refresh": map[string]any{"type": "boolean"}}, "root"), "annotations": rwAnnotations(true, false)},
		map[string]any{"name": "smart_search", "title": "Fast indexed code search", "description": "Search the RAM workspace index by path, content and symbol relevance. Faster than repeated filesystem scans for source-heavy projects.", "inputSchema": schema(map[string]any{"root": rootProp, "query": map[string]any{"type": "string"}, "queries": stringArray, "extensions": stringArray, "max_results": map[string]any{"type": "integer", "minimum": 1, "maximum": 200}}, "root"), "annotations": rwAnnotations(true, false)},
		map[string]any{"name": "project_search_and_read", "title": "Search and read project context", "description": "Search the indexed project and read the highest-ranking source files in parallel in one MCP roundtrip.", "inputSchema": schema(map[string]any{"root": rootProp, "queries": stringArray, "extensions": stringArray, "max_files": map[string]any{"type": "integer", "minimum": 1, "maximum": 64}, "max_bytes_per_file": map[string]any{"type": "integer", "minimum": 1024}}, "root", "queries"), "annotations": rwAnnotations(true, false)},
		map[string]any{"name": "read_files", "title": "Read many files in parallel", "description": "Read up to 64 files concurrently in one call.", "inputSchema": schema(map[string]any{"root": rootProp, "paths": stringArray, "encoding": map[string]any{"type": "string", "enum": []string{"text", "base64"}}, "limit_bytes_per_file": map[string]any{"type": "integer", "minimum": 1}}, "root", "paths"), "annotations": rwAnnotations(true, false)},
		map[string]any{"name": "write_files", "title": "Write many files", "description": "Create or overwrite multiple text files in one roundtrip.", "inputSchema": schema(map[string]any{"root": rootProp, "files": map[string]any{"type": "array", "items": fileWriteItem}}, "root", "files"), "annotations": rwAnnotations(false, true)},
		map[string]any{"name": "replace_many", "title": "Transactional multi-file replace", "description": "Apply exact replacements across multiple files as one transaction. If preparation or a write fails, already-written files are restored.", "inputSchema": schema(map[string]any{"root": rootProp, "edits": map[string]any{"type": "array", "items": replaceItem}}, "root", "edits"), "annotations": rwAnnotations(false, true)},
		map[string]any{"name": "apply_patch_set", "title": "Apply explicit patch set", "description": "Apply a batch of write, replace and mkdir operations without repeated MCP roundtrips.", "inputSchema": schema(map[string]any{"root": rootProp, "operations": map[string]any{"type": "array", "items": patchItem}}, "root", "operations"), "annotations": rwAnnotations(false, true)},
		map[string]any{"name": "batch_tools", "title": "Batch MCP operations", "description": "Run multiple MCP tool operations in one request, sequentially or concurrently. Nested batch_tools calls are rejected.", "inputSchema": schema(map[string]any{"calls": map[string]any{"type": "array", "items": callItem}, "parallel": map[string]any{"type": "boolean"}}, "calls"), "annotations": rwAnnotations(false, true)},
		map[string]any{"name": "find_symbol", "title": "Find code symbol", "description": "Find indexed classes, interfaces, structs, records, methods and functions without reading entire source files.", "inputSchema": schema(map[string]any{"root": rootProp, "symbol": map[string]any{"type": "string"}}, "root", "symbol"), "annotations": rwAnnotations(true, false)},
		map[string]any{"name": "read_symbol", "title": "Read code symbol", "description": "Read only the source region belonging to a named indexed symbol instead of transferring the whole file.", "inputSchema": schema(map[string]any{"root": rootProp, "symbol": map[string]any{"type": "string"}, "path": pathProp, "max_lines": map[string]any{"type": "integer", "minimum": 1, "maximum": 1000}}, "root", "symbol"), "annotations": rwAnnotations(true, false)},
		map[string]any{"name": "find_references", "title": "Find symbol references", "description": "Find word-level references to a symbol across indexed text and return compact line snippets.", "inputSchema": schema(map[string]any{"root": rootProp, "symbol": map[string]any{"type": "string"}, "max_results": map[string]any{"type": "integer", "minimum": 1, "maximum": 500}}, "root", "symbol"), "annotations": rwAnnotations(true, false)},
		map[string]any{"name": "get_context", "title": "Get compact code context", "description": "Fetch definitions, source slices, references, related files and related tests for a symbol in one roundtrip. Uses the lightweight RAM code index rather than downloading whole files.", "inputSchema": schema(map[string]any{"root": rootProp, "symbol": map[string]any{"type": "string"}, "max_definitions": map[string]any{"type": "integer", "minimum": 1, "maximum": 32}, "max_references": map[string]any{"type": "integer", "minimum": 1, "maximum": 200}, "max_lines_per_definition": map[string]any{"type": "integer", "minimum": 20, "maximum": 600}}, "root", "symbol"), "annotations": rwAnnotations(true, false)},
		map[string]any{"name": "workspace_session_open", "title": "Open cached workspace session", "description": "Capture a hash baseline for a workspace or subdirectory so later calls can request only changes.", "inputSchema": schema(map[string]any{"root": rootProp, "path": pathProp, "refresh": map[string]any{"type": "boolean"}}, "root"), "annotations": rwAnnotations(true, false)},
		map[string]any{"name": "workspace_changes_since", "title": "Get workspace deltas", "description": "Return only added, modified and deleted indexed files since a workspace session baseline.", "inputSchema": schema(map[string]any{"session_id": map[string]any{"type": "string"}}, "session_id"), "annotations": rwAnnotations(true, false)},
		map[string]any{"name": "project_snapshot", "title": "Inspect project once", "description": "Return project type, key files, RAM-index stats, suggested build/test commands and compact Git status/diff in one call.", "inputSchema": schema(map[string]any{"root": rootProp, "path": pathProp}, "root", "path"), "annotations": rwAnnotations(true, false)},
		map[string]any{"name": "git_status_diff", "title": "Git status and diff", "description": "Return compact Git status, diff stat and diff for a project in one call.", "inputSchema": schema(map[string]any{"root": rootProp, "path": pathProp, "max_bytes": map[string]any{"type": "integer", "minimum": 1024}}, "root", "path"), "annotations": rwAnnotations(true, false)},
		map[string]any{"name": "build_project", "title": "Build project", "description": "Auto-detect and build .NET, Go, Node, Rust or CMake projects and return structured compiler diagnostics instead of a huge raw log.", "inputSchema": schema(map[string]any{"root": rootProp, "path": pathProp, "command": map[string]any{"type": "string"}, "timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 1800}}, "root", "path"), "annotations": rwAnnotations(false, false)},
		map[string]any{"name": "run_tests", "title": "Run project tests", "description": "Auto-detect and run project tests with structured diagnostics.", "inputSchema": schema(map[string]any{"root": rootProp, "path": pathProp, "command": map[string]any{"type": "string"}, "timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 1800}}, "root", "path"), "annotations": rwAnnotations(false, false)},
		map[string]any{"name": "build_fix_context", "title": "Build with error context", "description": "Build a project and return structured compiler errors plus nearby source lines for the first failing files.", "inputSchema": schema(map[string]any{"root": rootProp, "path": pathProp, "command": map[string]any{"type": "string"}, "timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 1800}}, "root", "path"), "annotations": rwAnnotations(false, false)},
		map[string]any{"name": "parallel_checks", "title": "Run checks concurrently", "description": "Run independent validation commands concurrently using Go goroutines and return ordered structured results.", "inputSchema": schema(map[string]any{"root": rootProp, "path": pathProp, "commands": stringArray, "timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 1800}}, "root", "path", "commands"), "annotations": rwAnnotations(false, false)},
		map[string]any{"name": "shell_session_start", "title": "Start persistent command shell", "description": "Start a persistent hidden cmd.exe session in a workspace so repeated commands avoid process startup overhead.", "inputSchema": schema(map[string]any{"root": rootProp, "path": pathProp}, "root", "path"), "annotations": rwAnnotations(false, true)},
		map[string]any{"name": "shell_session_exec", "title": "Run command in persistent shell", "description": "Execute a command in an existing persistent shell session and wait for a private completion marker.", "inputSchema": schema(map[string]any{"session_id": map[string]any{"type": "string"}, "command": map[string]any{"type": "string"}, "timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 1800}}, "session_id", "command"), "annotations": rwAnnotations(false, true)},
		map[string]any{"name": "shell_session_stop", "title": "Stop persistent shell", "description": "Stop a persistent local command session.", "inputSchema": schema(map[string]any{"session_id": map[string]any{"type": "string"}}, "session_id"), "annotations": rwAnnotations(false, true)},
		map[string]any{"name": "apply_and_validate", "title": "Apply edits and validate", "description": "Apply a multi-file patch set, run build/test or supplied validation commands, and optionally roll back automatically when validation fails.", "inputSchema": schema(map[string]any{"root": rootProp, "path": pathProp, "operations": map[string]any{"type": "array", "items": patchItem}, "validation_commands": stringArray, "include_tests": map[string]any{"type": "boolean"}, "parallel_validation": map[string]any{"type": "boolean"}, "rollback_on_failure": map[string]any{"type": "boolean"}, "continue_on_failure": map[string]any{"type": "boolean"}, "timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 1800}}, "root", "path", "operations"), "annotations": rwAnnotations(false, true)},
		map[string]any{"name": "agent_bus_bootstrap", "title": "Read Agent Bus bootstrap", "description": "MAIN-CHAT BOOTSTRAP. Read the embedded AGENT-BUS-INSTRUCTIONS.txt. Use this when learning the worker protocol or whenever the main chat needs to recover the orchestration procedure.", "inputSchema": schema(map[string]any{}), "annotations": rwAnnotations(true, false)},
		map[string]any{"name": "coding_parallel_start", "title": "Automatically parallelize a coding task", "description": "MANDATORY MAIN-CHAT ENTRY POINT for EVERY coding/project change, including follow-up changes and small edits, even when the user never mentions workers. Creates a job and launches distinct preassigned workers. The main chat is permanently monitor/validator only: never implement, integrate, patch, move or delete user-project code yourself. Collect after workers finish, validate read-only/build/test, and delegate every defect/conflict/integration fix through another coding_parallel_start job. Default 2 workers: implementation + validation.", "inputSchema": schema(map[string]any{"root": rootProp, "goal": map[string]any{"type": "string"}, "title": map[string]any{"type": "string"}, "project_path": pathProp, "workers": map[string]any{"type": "integer", "minimum": 2, "maximum": 8}, "backend": map[string]any{"type": "string", "enum": []string{"hybrid", "api", "webview"}}, "model": map[string]any{"type": "string"}}, "root", "goal"), "annotations": rwAnnotations(false, false)},
		map[string]any{"name": "agent_workers_launch", "title": "Launch parallel workers", "description": "MAIN-CHAT ORCHESTRATOR. Launch workers for the newest or specified Agent Bus job. WebView workers are atomically preassigned different task IDs and unique worker IDs before their windows open. After launch, the main chat must not implement the worker-owned tasks; it should only observe status until worker execution ends, then collect/integrate/validate. backend=api uses billed Responses API; backend=webview uses visible ChatGPT WebView2 workers; hybrid prefers enabled API workers.", "inputSchema": schema(map[string]any{"root": rootProp, "job_id": map[string]any{"type": "string"}, "count": map[string]any{"type": "integer", "minimum": 1, "maximum": 8}, "backend": map[string]any{"type": "string", "enum": []string{"hybrid", "api", "webview"}}, "model": map[string]any{"type": "string"}, "force": map[string]any{"type": "boolean", "description": "Bypass the 90-second duplicate-launch guard. Use only for an intentional second worker wave."}}, "root"), "annotations": rwAnnotations(false, false)},
		map[string]any{"name": "agent_workers_status", "title": "Worker orchestration status", "description": "MAIN-CHAT helper. Show the newest or specified Agent Bus job status. While any task is pending/working, treat workers as owners of implementation and do not duplicate their work in the main chat.", "inputSchema": schema(map[string]any{"root": rootProp, "job_id": map[string]any{"type": "string"}}, "root"), "annotations": rwAnnotations(true, false)},
		map[string]any{"name": "agent_workers_collect", "title": "Collect worker results", "description": "MAIN-CHAT helper. Collect results only after all pending/working tasks finish. If workers are still active this tool deliberately returns workers_still_active rather than partial results. After collection the main chat remains validator-only: do not integrate, patch or resolve code conflicts directly. Validate the shared workspace; any defect or integration issue must be delegated through a new coding_parallel_start job.", "inputSchema": schema(map[string]any{"root": rootProp, "job_id": map[string]any{"type": "string"}, "merge": map[string]any{"type": "boolean"}}, "root"), "annotations": rwAnnotations(true, false)},
		map[string]any{"name": "agent_job_create", "title": "Create multi-chat agent job", "description": "Create a file-based multi-agent job under .mcp-agents with independent task text files and a worker instruction. Other ChatGPT chats can claim tasks and submit results through MCP without browser scraping.", "inputSchema": schema(map[string]any{"root": rootProp, "title": map[string]any{"type": "string"}, "project_path": pathProp, "shared_context": map[string]any{"type": "string"}, "expected_workers": map[string]any{"type": "integer", "minimum": 1, "maximum": 32}, "tasks": map[string]any{"type": "array", "items": taskItem}}, "root", "title", "tasks"), "annotations": rwAnnotations(false, false)},
		map[string]any{"name": "coding_job_create", "title": "Create parallel coding worker job", "description": "Create 2-8 concrete, non-overlapping implementation/validation tasks for one coding goal and seed them with a local project snapshot. Tasks are designed for real workspace changes, not advisory scouting. Main chat should normally use coding_parallel_start instead so job creation and launch happen together.", "inputSchema": schema(map[string]any{"root": rootProp, "goal": map[string]any{"type": "string"}, "title": map[string]any{"type": "string"}, "project_path": pathProp, "workers": map[string]any{"type": "integer", "minimum": 2, "maximum": 8}}, "root", "goal"), "annotations": rwAnnotations(false, false)},
		map[string]any{"name": "agent_worker_start", "title": "Start this chat as a worker", "description": "AUTO-WORKER ENTRY POINT. Use immediately when an AUTO WORKER START prompt is received. If job_id and worker_id are supplied by the launcher, return that worker's already preassigned unique task; otherwise atomically claim one pending task. Work on exactly that one task, submit it, and never claim a second task in this chat.", "inputSchema": schema(map[string]any{"root": rootProp, "job_id": map[string]any{"type": "string"}, "worker_id": map[string]any{"type": "string"}, "stale_after_seconds": map[string]any{"type": "integer", "minimum": 60, "maximum": 86400}}, "root"), "annotations": rwAnnotations(false, false)},
		map[string]any{"name": "agent_task_claim", "title": "Claim next agent task", "description": "Atomically claim the next pending task from a file-based agent job. Stale worker claims can be automatically released.", "inputSchema": schema(map[string]any{"root": rootProp, "job_id": map[string]any{"type": "string"}, "worker_id": map[string]any{"type": "string"}, "stale_after_seconds": map[string]any{"type": "integer", "minimum": 60, "maximum": 86400}}, "root", "job_id"), "annotations": rwAnnotations(false, false)},
		map[string]any{"name": "agent_task_heartbeat", "title": "Agent task heartbeat", "description": "Refresh a worker claim while a ChatGPT worker is still handling its task.", "inputSchema": schema(map[string]any{"root": rootProp, "job_id": map[string]any{"type": "string"}, "task_id": map[string]any{"type": "string"}, "worker_id": map[string]any{"type": "string"}}, "root", "job_id", "task_id"), "annotations": rwAnnotations(false, false)},
		map[string]any{"name": "agent_task_submit", "title": "Submit agent result", "description": "Write a worker result into the job mailbox and mark the claimed task complete or failed.", "inputSchema": schema(map[string]any{"root": rootProp, "job_id": map[string]any{"type": "string"}, "task_id": map[string]any{"type": "string"}, "worker_id": map[string]any{"type": "string"}, "result": map[string]any{"type": "string"}, "summary": map[string]any{"type": "string"}, "files": stringArray, "failed": map[string]any{"type": "boolean"}, "error": map[string]any{"type": "string"}}, "root", "job_id", "task_id", "result"), "annotations": rwAnnotations(false, false)},
		map[string]any{"name": "agent_job_status", "title": "Agent job status", "description": "Show pending, working, complete and failed worker tasks in a multi-chat job.", "inputSchema": schema(map[string]any{"root": rootProp, "job_id": map[string]any{"type": "string"}}, "root", "job_id"), "annotations": rwAnnotations(true, false)},
		map[string]any{"name": "agent_job_results", "title": "Collect agent results", "description": "Collect all completed worker result files and optionally merge them into merged.txt for the main ChatGPT.", "inputSchema": schema(map[string]any{"root": rootProp, "job_id": map[string]any{"type": "string"}, "merge": map[string]any{"type": "boolean"}}, "root", "job_id"), "annotations": rwAnnotations(true, false)},
		map[string]any{"name": "agent_jobs_list", "title": "List agent jobs", "description": "List recent file-based multi-chat jobs and their status counts.", "inputSchema": schema(map[string]any{"root": rootProp, "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 100}}, "root"), "annotations": rwAnnotations(true, false)},
		map[string]any{"name": "api_agents_parallel", "title": "Optional OpenAI API subagents", "description": "OPTIONAL/BILLED: run independent OpenAI Responses API tasks concurrently and return their outputs. Requires separately billed API access and must be enabled in config.", "inputSchema": schema(map[string]any{"tasks": map[string]any{"type": "array", "items": apiTaskItem}, "model": map[string]any{"type": "string"}, "max_agents": map[string]any{"type": "integer", "minimum": 1, "maximum": 16}, "max_output_tokens": map[string]any{"type": "integer", "minimum": 1}}, "tasks"), "annotations": rwAnnotations(false, false)},
		map[string]any{"name": "api_agents_run_job", "title": "Run pending job tasks with API agents", "description": "OPTIONAL/BILLED: run the pending tasks of a file-based agent job through the OpenAI Responses API in parallel and write the outputs back into the same job mailbox.", "inputSchema": schema(map[string]any{"root": rootProp, "job_id": map[string]any{"type": "string"}, "model": map[string]any{"type": "string"}, "max_agents": map[string]any{"type": "integer", "minimum": 1, "maximum": 16}}, "root", "job_id"), "annotations": rwAnnotations(false, false)},
	)
	workerImplementationTools := map[string]bool{
		"create_directory": true, "write_file": true, "replace_text": true, "copy_path": true, "move_path": true, "delete_path": true,
		"write_files": true, "replace_many": true, "apply_patch_set": true, "apply_and_validate": true,
		"shell_session_start": true, "shell_session_exec": true, "shell_session_stop": true,
	}
	for _, tool := range tools {
		name, _ := tool["name"].(string)
		if !workerImplementationTools[name] {
			continue
		}
		desc, _ := tool["description"].(string)
		tool["description"] = "ALWAYS-WORKERS ROLE: use this for implementation inside a worker task. The MAIN chat must not use this to implement a user's coding/change request; main must delegate via coding_parallel_start and remain monitor/validator only. " + desc
	}

	tools = append(tools,
		map[string]any{"name": "candidate_parallel_validate", "title": "Validate competing patches in parallel", "description": "Create isolated temporary Git worktrees for up to 8 candidate patch sets, apply each candidate, run validation concurrently with Go goroutines, and recommend a successful candidate without modifying the original workspace.", "inputSchema": schema(map[string]any{"root": rootProp, "path": pathProp, "candidates": map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}, "operations": map[string]any{"type": "array", "items": patchItem}}, "required": []string{"operations"}, "additionalProperties": false}}, "validation_commands": stringArray, "include_tests": map[string]any{"type": "boolean"}, "timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 1800}}, "root", "path", "candidates"), "annotations": rwAnnotations(false, true)},
		map[string]any{"name": "affected_tests", "title": "Find likely affected tests", "description": "Use changed filenames and indexed code symbols to rank test files likely affected by the current edits, reducing unnecessary test runs.", "inputSchema": schema(map[string]any{"root": rootProp, "path": pathProp, "changed_files": stringArray}, "root"), "annotations": rwAnnotations(true, false)},
	)
	return tools
}

func strArg(a map[string]any, key string) string { v, _ := a[key].(string); return v }
func boolArg(a map[string]any, key string) bool  { v, _ := a[key].(bool); return v }
func intArg(a map[string]any, key string, def int) int {
	switch v := a[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case json.Number:
		i, _ := v.Int64()
		return int(i)
	}
	return def
}

func (s *Server) CallTool(remote, name string, args map[string]any) (out map[string]any, err error) {
	entry := AuditEntry{Remote: remote, Tool: name}
	if r := strArg(args, "root"); r != "" {
		entry.Root = r
	}
	if p := strArg(args, "path"); p != "" {
		entry.Path = p
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			out = nil
			err = fmt.Errorf("internal tool panic in %s: %v", name, recovered)
		}
		entry.OK = err == nil
		if err != nil {
			entry.Error = err.Error()
		}
		audit(s.Config, entry)
	}()

	switch name {
	case "list_allowed_roots":
		// Keep this foundational discovery call intentionally minimal. Agent Bus
		// guidance is already provided by initialize.instructions and the
		// AGENT-BUS-INSTRUCTIONS MCP resource. Mutating the first root result made
		// root discovery unnecessarily stateful and previously exposed a nil-map
		// initialization bug in the GUI server runtime.
		return s.toolListRoots()
	case "stat_path":
		return s.toolStat(args)
	case "list_directory":
		return s.toolListDirectory(args)
	case "search_files":
		return s.toolSearch(args)
	case "read_file":
		return s.toolRead(args)
	case "create_directory":
		return s.toolMkdir(args)
	case "write_file":
		return s.toolWrite(args)
	case "replace_text":
		return s.toolReplace(args)
	case "copy_path":
		return s.toolCopy(args)
	case "move_path":
		return s.toolMove(args)
	case "delete_path":
		return s.toolDelete(args)
	case "run_command":
		return s.toolCommand(args)
	case "workspace_index":
		return s.toolWorkspaceIndex(args)
	case "smart_search":
		return s.toolSmartSearch(args)
	case "project_search_and_read":
		return s.toolProjectSearchRead(args)
	case "read_files":
		return s.toolReadFiles(args)
	case "write_files":
		return s.toolWriteFiles(args)
	case "replace_many":
		return s.toolReplaceMany(args)
	case "apply_patch_set":
		return s.toolPatchSet(args)
	case "batch_tools":
		return s.toolBatchCalls(remote, args)
	case "find_symbol":
		return s.toolFindSymbol(args)
	case "read_symbol":
		return s.toolReadSymbol(args)
	case "find_references":
		return s.toolFindReferences(args)
	case "get_context":
		return s.toolGetContext(args)
	case "workspace_session_open":
		return s.toolSessionOpen(args)
	case "workspace_changes_since":
		return s.toolChangesSince(args)
	case "project_snapshot":
		return s.toolProjectSnapshot(args)
	case "git_status_diff":
		return s.toolGitStatusDiff(args)
	case "build_project":
		return s.toolBuildProject(args, false)
	case "run_tests":
		return s.toolBuildProject(args, true)
	case "build_fix_context":
		return s.toolBuildFixContext(args)
	case "parallel_checks":
		return s.toolParallelChecks(args)
	case "shell_session_start":
		return s.toolShellStart(args)
	case "shell_session_exec":
		return s.toolShellExec(args)
	case "shell_session_stop":
		return s.toolShellStop(args)
	case "apply_and_validate":
		return s.toolApplyAndValidate(args)
	case "agent_bus_bootstrap":
		return s.toolAgentBusBootstrap(args)
	case "coding_parallel_start":
		return s.toolCodingParallelStart(args)
	case "agent_workers_launch":
		return s.toolAgentWorkersLaunch(args)
	case "agent_workers_status":
		return s.toolAgentWorkersStatus(args)
	case "agent_workers_collect":
		return s.toolAgentWorkersCollect(args)
	case "agent_job_create":
		return s.toolAgentJobCreate(args)
	case "coding_job_create":
		return s.toolCodingJobCreate(args)
	case "agent_worker_start":
		return s.toolAgentWorkerStart(args)
	case "agent_task_claim":
		return s.toolAgentTaskClaim(args)
	case "agent_task_heartbeat":
		return s.toolAgentHeartbeat(args)
	case "agent_task_submit":
		return s.toolAgentSubmit(args)
	case "agent_job_status":
		return s.toolAgentJobStatus(args)
	case "agent_job_results":
		return s.toolAgentJobResults(args)
	case "agent_jobs_list":
		return s.toolAgentJobsList(args)
	case "api_agents_parallel":
		return s.toolAPIAgentsParallel(args)
	case "api_agents_run_job":
		return s.toolAPIAgentsRunJob(args)
	case "candidate_parallel_validate":
		return s.toolCandidateValidate(args)
	case "affected_tests":
		return s.toolAffectedTests(args)
	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}

func (s *Server) toolListRoots() (map[string]any, error) {
	roots := make([]map[string]any, 0, len(s.Config.Roots))
	for _, r := range s.Config.Roots {
		roots = append(roots, map[string]any{"name": r.Name, "mode": r.Mode})
	}
	return map[string]any{"roots": roots, "permissions": s.Config.Permissions}, nil
}

func (s *Server) getRoot(args map[string]any, key string) (*RootConfig, error) {
	name := strArg(args, key)
	if name == "" {
		return nil, fmt.Errorf("%s is required", key)
	}
	return s.Config.FindRoot(name)
}

func (s *Server) toolStat(args map[string]any) (map[string]any, error) {
	if !s.Config.Permissions.Read {
		return nil, fmt.Errorf("read permission is disabled")
	}
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	p, err := resolvePath(r, strArg(args, "path"), true)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	return map[string]any{"name": info.Name(), "size": info.Size(), "is_dir": info.IsDir(), "mode": info.Mode().String(), "modified": info.ModTime().UTC().Format(time.RFC3339), "relative_path": relDisplay(r, p)}, nil
}

func relDisplay(r *RootConfig, p string) string {
	rel, _ := filepath.Rel(r.Canonical, p)
	return filepath.ToSlash(rel)
}

func (s *Server) toolListDirectory(args map[string]any) (map[string]any, error) {
	if !s.Config.Permissions.Read {
		return nil, fmt.Errorf("read permission is disabled")
	}
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	base, err := resolvePath(r, strArg(args, "path"), true)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(base)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("path is not a directory")
	}
	recursive := boolArg(args, "recursive")
	maxDepth := intArg(args, "max_depth", 3)
	if maxDepth < 0 {
		maxDepth = 0
	}
	if maxDepth > 20 {
		maxDepth = 20
	}
	var entries []map[string]any
	err = filepath.WalkDir(base, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == base {
			return nil
		}
		rel, _ := filepath.Rel(base, p)
		depth := len(strings.Split(filepath.Clean(rel), string(filepath.Separator)))
		if !recursive && depth > 1 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if recursive && depth > maxDepth {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		entries = append(entries, map[string]any{"path": filepath.ToSlash(relDisplay(r, p)), "name": d.Name(), "is_dir": d.IsDir(), "size": info.Size(), "modified": info.ModTime().UTC().Format(time.RFC3339)})
		if len(entries) >= 2000 {
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"entries": entries, "truncated": len(entries) >= 2000}, nil
}

func (s *Server) toolSearch(args map[string]any) (map[string]any, error) {
	if !s.Config.Permissions.Read {
		return nil, fmt.Errorf("read permission is disabled")
	}
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	base, err := resolvePath(r, strArg(args, "path"), true)
	if err != nil {
		return nil, err
	}
	query := strings.ToLower(strArg(args, "query"))
	contentQ := strArg(args, "content_query")
	max := intArg(args, "max_results", 100)
	if max < 1 {
		max = 1
	}
	if max > 200 {
		max = 200
	}
	var results []map[string]any
	var scannedBytes int64
	err = filepath.WalkDir(base, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if len(results) >= max {
			return fs.SkipAll
		}
		if d.IsDir() {
			name := strings.ToLower(d.Name())
			if name == ".git" || name == "node_modules" || name == ".vs" || name == "dist" || name == "build" {
				if p != base {
					return filepath.SkipDir
				}
			}
			return nil
		}
		rel := relDisplay(r, p)
		pathMatch := query == "" || strings.Contains(strings.ToLower(rel), query)
		contentMatch := contentQ == ""
		if contentQ != "" {
			info, err := d.Info()
			if err == nil && info.Size() <= s.Config.MaxReadBytes && scannedBytes < 16<<20 {
				b, err := os.ReadFile(p)
				if err == nil {
					scannedBytes += int64(len(b))
					if !bytes.Contains(b, []byte{0}) {
						contentMatch = strings.Contains(strings.ToLower(string(b)), strings.ToLower(contentQ))
					}
				}
			}
		}
		if pathMatch && contentMatch {
			results = append(results, map[string]any{"path": filepath.ToSlash(rel)})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"results": results, "count": len(results), "truncated": len(results) >= max}, nil
}

func (s *Server) toolRead(args map[string]any) (map[string]any, error) {
	if !s.Config.Permissions.Read {
		return nil, fmt.Errorf("read permission is disabled")
	}
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	p, err := resolvePath(r, strArg(args, "path"), true)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("path is a directory")
	}
	offset := int64(intArg(args, "offset", 0))
	limit := int64(intArg(args, "limit_bytes", int(s.Config.MaxReadBytes)))
	if limit <= 0 || limit > s.Config.MaxReadBytes {
		limit = s.Config.MaxReadBytes
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return nil, err
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	truncated := int64(len(b)) > limit
	if truncated {
		b = b[:limit]
	}
	enc := strArg(args, "encoding")
	if enc == "" {
		enc = "text"
	}
	data := ""
	if enc == "base64" {
		data = base64.StdEncoding.EncodeToString(b)
	} else if enc == "text" {
		if bytes.Contains(b, []byte{0}) {
			return nil, fmt.Errorf("file appears binary; retry with encoding=base64")
		}
		data = string(b)
	} else {
		return nil, fmt.Errorf("encoding must be text or base64")
	}
	return map[string]any{"path": filepath.ToSlash(relDisplay(r, p)), "encoding": enc, "offset": offset, "bytes_returned": len(b), "truncated": truncated, "data": data}, nil
}

func (s *Server) toolMkdir(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	if err = requireWritable(s.Config, r); err != nil {
		return nil, err
	}
	p, err := resolvePath(r, strArg(args, "path"), false)
	if err != nil {
		return nil, err
	}
	if p == r.Canonical {
		return nil, fmt.Errorf("refusing to create/modify root directory itself")
	}
	if err := os.MkdirAll(p, 0755); err != nil {
		return nil, err
	}
	s.ensureEngine().InvalidateRoot(r.Name)
	return map[string]any{"created": true, "path": filepath.ToSlash(relDisplay(r, p))}, nil
}

func backupFile(path string) (string, error) {
	stamp := time.Now().UTC().Format("20060102T150405.000000000Z")
	backup := path + ".mcp-backup-" + stamp
	in, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(backup, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return backup, err
}

func (s *Server) toolWrite(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	if err = requireWritable(s.Config, r); err != nil {
		return nil, err
	}
	p, err := resolvePath(r, strArg(args, "path"), false)
	if err != nil {
		return nil, err
	}
	if p == r.Canonical {
		return nil, fmt.Errorf("refusing to write root directory")
	}
	content := []byte(strArg(args, "content"))
	if int64(len(content)) > s.Config.MaxWriteBytes {
		return nil, fmt.Errorf("content exceeds max_write_bytes")
	}
	_, statErr := os.Stat(p)
	exists := statErr == nil
	if exists && !boolArg(args, "overwrite") {
		return nil, fmt.Errorf("file exists; set overwrite=true to replace it")
	}
	if exists {
		info, _ := os.Stat(p)
		if info != nil && info.IsDir() {
			return nil, fmt.Errorf("path is a directory")
		}
	}
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		return nil, err
	}
	backup := ""
	if exists && s.Config.BackupBeforeOverwrite {
		backup, err = backupFile(p)
		if err != nil {
			return nil, fmt.Errorf("backup failed: %w", err)
		}
	}
	if err := os.WriteFile(p, content, 0644); err != nil {
		return nil, err
	}
	out := map[string]any{"written": len(content), "path": filepath.ToSlash(relDisplay(r, p)), "overwrote": exists}
	if backup != "" {
		out["backup_path"] = filepath.ToSlash(relDisplay(r, backup))
	}
	s.ensureEngine().InvalidateRoot(r.Name)
	return out, nil
}

func (s *Server) toolReplace(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	if err = requireWritable(s.Config, r); err != nil {
		return nil, err
	}
	p, err := resolvePath(r, strArg(args, "path"), true)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("path is a directory")
	}
	if info.Size() > s.Config.MaxWriteBytes {
		return nil, fmt.Errorf("file exceeds max_write_bytes")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	if bytes.Contains(b, []byte{0}) {
		return nil, fmt.Errorf("binary file replacement is not supported")
	}
	old := strArg(args, "old_text")
	if old == "" {
		return nil, fmt.Errorf("old_text must not be empty")
	}
	newText := strArg(args, "new_text")
	src := string(b)
	count := strings.Count(src, old)
	if count == 0 {
		return nil, fmt.Errorf("old_text was not found")
	}
	replaced := 1
	dst := strings.Replace(src, old, newText, 1)
	if boolArg(args, "replace_all") {
		replaced = count
		dst = strings.ReplaceAll(src, old, newText)
	}
	if int64(len(dst)) > s.Config.MaxWriteBytes {
		return nil, fmt.Errorf("result exceeds max_write_bytes")
	}
	backup := ""
	if s.Config.BackupBeforeOverwrite {
		backup, err = backupFile(p)
		if err != nil {
			return nil, err
		}
	}
	if err := os.WriteFile(p, []byte(dst), info.Mode().Perm()); err != nil {
		return nil, err
	}
	out := map[string]any{"replacements": replaced, "path": filepath.ToSlash(relDisplay(r, p))}
	if backup != "" {
		out["backup_path"] = filepath.ToSlash(relDisplay(r, backup))
	}
	s.ensureEngine().InvalidateRoot(r.Name)
	return out, nil
}

func copyFile(src, dst string, overwrite bool) error {
	si, err := os.Stat(src)
	if err != nil {
		return err
	}
	if _, err := os.Stat(dst); err == nil && !overwrite {
		return fmt.Errorf("destination exists")
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	out, err := os.OpenFile(dst, flags, si.Mode().Perm())
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}
func copyTree(src, dst string, overwrite bool) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to copy symlink %s", p)
		}
		return copyFile(p, target, overwrite)
	})
}

func (s *Server) toolCopy(args map[string]any) (map[string]any, error) {
	if !s.Config.Permissions.CopyMove {
		return nil, fmt.Errorf("copy_move permission is disabled")
	}
	sr, err := s.getRoot(args, "source_root")
	if err != nil {
		return nil, err
	}
	dr, err := s.getRoot(args, "dest_root")
	if err != nil {
		return nil, err
	}
	if err = requireWritable(s.Config, dr); err != nil {
		return nil, err
	}
	src, err := resolvePath(sr, strArg(args, "source_path"), true)
	if err != nil {
		return nil, err
	}
	dst, err := resolvePath(dr, strArg(args, "dest_path"), false)
	if err != nil {
		return nil, err
	}
	info, _ := os.Stat(src)
	overwrite := boolArg(args, "overwrite")
	if info.IsDir() {
		err = copyTree(src, dst, overwrite)
	} else {
		err = copyFile(src, dst, overwrite)
	}
	if err != nil {
		return nil, err
	}
	s.ensureEngine().InvalidateRoot(dr.Name)
	return map[string]any{"copied": true, "source": filepath.ToSlash(relDisplay(sr, src)), "destination": filepath.ToSlash(relDisplay(dr, dst))}, nil
}

func (s *Server) toolMove(args map[string]any) (map[string]any, error) {
	if !s.Config.Permissions.CopyMove {
		return nil, fmt.Errorf("copy_move permission is disabled")
	}
	sr, err := s.getRoot(args, "source_root")
	if err != nil {
		return nil, err
	}
	dr, err := s.getRoot(args, "dest_root")
	if err != nil {
		return nil, err
	}
	if err = requireWritable(s.Config, sr); err != nil {
		return nil, fmt.Errorf("source: %w", err)
	}
	if err = requireWritable(s.Config, dr); err != nil {
		return nil, fmt.Errorf("destination: %w", err)
	}
	src, err := resolvePath(sr, strArg(args, "source_path"), true)
	if err != nil {
		return nil, err
	}
	dst, err := resolvePath(dr, strArg(args, "dest_path"), false)
	if err != nil {
		return nil, err
	}
	overwrite := boolArg(args, "overwrite")
	if _, err := os.Stat(dst); err == nil {
		if !overwrite {
			return nil, fmt.Errorf("destination exists")
		}
		if err := os.RemoveAll(dst); err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return nil, err
	}
	if err := os.Rename(src, dst); err != nil {
		info, _ := os.Stat(src)
		if info.IsDir() {
			err = copyTree(src, dst, overwrite)
		} else {
			err = copyFile(src, dst, overwrite)
		}
		if err != nil {
			return nil, err
		}
		if err := os.RemoveAll(src); err != nil {
			return nil, fmt.Errorf("copied but failed to remove source: %w", err)
		}
	}
	s.ensureEngine().InvalidateRoot(sr.Name)
	s.ensureEngine().InvalidateRoot(dr.Name)
	return map[string]any{"moved": true, "source": filepath.ToSlash(relDisplay(sr, src)), "destination": filepath.ToSlash(relDisplay(dr, dst))}, nil
}

func (s *Server) toolDelete(args map[string]any) (map[string]any, error) {
	if !s.Config.Permissions.Delete {
		return nil, fmt.Errorf("delete permission is disabled")
	}
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	if err = requireWritable(s.Config, r); err != nil {
		return nil, err
	}
	p, err := resolvePath(r, strArg(args, "path"), true)
	if err != nil {
		return nil, err
	}
	if p == r.Canonical {
		return nil, fmt.Errorf("refusing to delete configured root")
	}
	info, _ := os.Stat(p)
	if info.IsDir() && !boolArg(args, "recursive") {
		return nil, fmt.Errorf("directory deletion requires recursive=true")
	}
	if info.IsDir() {
		err = os.RemoveAll(p)
	} else {
		err = os.Remove(p)
	}
	if err != nil {
		return nil, err
	}
	s.ensureEngine().InvalidateRoot(r.Name)
	return map[string]any{"deleted": true, "path": filepath.ToSlash(relDisplay(r, p))}, nil
}

func (s *Server) toolCommand(args map[string]any) (map[string]any, error) {
	if !s.Config.Permissions.RunCommands {
		return nil, fmt.Errorf("run_commands permission is disabled")
	}
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	wd, err := resolvePath(r, strArg(args, "working_directory"), true)
	if err != nil {
		return nil, err
	}
	info, _ := os.Stat(wd)
	if !info.IsDir() {
		return nil, fmt.Errorf("working_directory is not a directory")
	}
	command := strings.TrimSpace(strArg(args, "command"))
	if command == "" {
		return nil, fmt.Errorf("command is required")
	}
	timeout := intArg(args, "timeout_seconds", 60)
	if timeout < 1 {
		timeout = 1
	}
	if timeout > 300 {
		timeout = 300
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd.exe", "/d", "/s", "/c", command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", command)
	}
	cmd.Dir = wd
	hideConsoleWindow(cmd)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	runErr := cmd.Run()
	output := buf.String()
	if len(output) > 256<<10 {
		output = output[:256<<10] + "\n[output truncated]"
	}
	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("command timed out; partial output:\n%s", output)
	}
	exit := 0
	if runErr != nil {
		if ee, ok := runErr.(*exec.ExitError); ok {
			exit = ee.ExitCode()
		} else {
			return nil, runErr
		}
	}
	return map[string]any{"exit_code": exit, "output": output, "warning": "run_command is not sandboxed; keep this permission disabled unless needed"}, nil
}
