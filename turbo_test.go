package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testServer(t *testing.T) (*Server, *RootConfig, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := DefaultConfig()
	cfg.Permissions.RunCommands = true
	cfg.Roots = []RootConfig{{Name: "work", Path: dir, Mode: "readwrite"}}
	if err := cfg.Prepare(); err != nil {
		t.Fatal(err)
	}
	return &Server{Config: cfg, Engine: NewWorkspaceEngine()}, &cfg.Roots[0], dir
}

func TestIndexSearchAndSymbols(t *testing.T) {
	s, _, dir := testServer(t)
	code := "namespace Demo;\npublic class Foo {\n public int Bar(int x) { return x + 1; }\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "Foo.cs"), []byte(code), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.toolWorkspaceIndex(map[string]any{"root": "work", "refresh": true}); err != nil {
		t.Fatal(err)
	}
	got, err := s.toolFindSymbol(map[string]any{"root": "work", "symbol": "Foo"})
	if err != nil {
		t.Fatal(err)
	}
	if got["count"].(int) < 1 {
		t.Fatalf("no Foo symbol: %#v", got)
	}
	sr, err := s.toolSmartSearch(map[string]any{"root": "work", "queries": []any{"Bar"}})
	if err != nil {
		t.Fatal(err)
	}
	if sr["count"].(int) < 1 {
		t.Fatalf("no search result: %#v", sr)
	}
}

func TestAgentBusRoundTrip(t *testing.T) {
	s, _, _ := testServer(t)
	job, err := s.toolAgentJobCreate(map[string]any{"root": "work", "title": "demo", "tasks": []any{map[string]any{"title": "inspect", "instructions": "inspect code"}}})
	if err != nil {
		t.Fatal(err)
	}
	id := job["job_id"].(string)
	claim, err := s.toolAgentTaskClaim(map[string]any{"root": "work", "job_id": id, "worker_id": "w1"})
	if err != nil {
		t.Fatal(err)
	}
	tid := claim["task_id"].(string)
	if _, err := s.toolAgentSubmit(map[string]any{"root": "work", "job_id": id, "task_id": tid, "worker_id": "w1", "result": "done", "summary": "ok"}); err != nil {
		t.Fatal(err)
	}
	res, err := s.toolAgentJobResults(map[string]any{"root": "work", "job_id": id, "merge": true})
	if err != nil {
		t.Fatal(err)
	}
	if res["completed"].(int) != 1 {
		t.Fatalf("bad results %#v", res)
	}
}

func TestReplaceMany(t *testing.T) {
	s, _, dir := testServer(t)
	p := filepath.Join(dir, "a.txt")
	_ = os.WriteFile(p, []byte("alpha beta"), 0644)
	_, err := s.toolReplaceMany(map[string]any{"root": "work", "edits": []any{map[string]any{"path": "a.txt", "old_text": "beta", "new_text": "gamma"}}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if string(b) != "alpha gamma" {
		t.Fatalf("got %q", b)
	}
}

func TestBuildDiagnostics(t *testing.T) {
	e, w := parseBuildDiagnostics("C:\\x\\Foo.cs(12,3): error CS1002: ; expected [x.csproj]\nmain.go:4:2: undefined: X\n")
	if len(e) < 2 {
		t.Fatalf("errors=%#v warnings=%#v", e, w)
	}
}

func TestGetContextBundlesDefinitionAndReferences(t *testing.T) {
	s, _, dir := testServer(t)
	code := "namespace Demo;\npublic class Foo {\n public int Bar(int x) { return x + 1; }\n public int Baz() { return Bar(2); }\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "Foo.cs"), []byte(code), 0644); err != nil {
		t.Fatal(err)
	}
	ctx, err := s.toolGetContext(map[string]any{"root": "work", "symbol": "Bar"})
	if err != nil {
		t.Fatal(err)
	}
	defs, _ := ctx["definitions"].([]map[string]any)
	refs, _ := ctx["references"].([]map[string]any)
	if len(defs) == 0 || len(refs) < 2 {
		t.Fatalf("unexpected context: %#v", ctx)
	}
}

func TestCodingJobCreate(t *testing.T) {
	s, _, dir := testServer(t)
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module demo\n\ngo 1.24\n"), 0644); err != nil {
		t.Fatal(err)
	}
	job, err := s.toolCodingJobCreate(map[string]any{"root": "work", "goal": "add provider", "project_path": ".", "workers": 4})
	if err != nil {
		t.Fatal(err)
	}
	id, _ := job["job_id"].(string)
	if id == "" {
		t.Fatalf("missing job id: %#v", job)
	}
	status, err := s.toolAgentJobStatus(map[string]any{"root": "work", "job_id": id})
	if err != nil {
		t.Fatal(err)
	}
	manifest, _ := status["manifest"].(*AgentJobManifest)
	if manifest == nil || len(manifest.Tasks) != 4 {
		t.Fatalf("unexpected worker count: %#v", status)
	}
}

func TestToolDefinitionsAreUniqueAndContainTurboTools(t *testing.T) {
	cfg := DefaultConfig()
	defs := ToolDefinitions(cfg)
	seen := map[string]bool{}
	for _, d := range defs {
		name, _ := d["name"].(string)
		if name == "" {
			t.Fatalf("tool without name: %#v", d)
		}
		if seen[name] {
			t.Fatalf("duplicate tool definition %q", name)
		}
		seen[name] = true
	}
	for _, name := range []string{"get_context", "coding_job_create", "candidate_parallel_validate", "apply_and_validate", "api_agents_parallel"} {
		if !seen[name] {
			t.Fatalf("missing turbo tool %q", name)
		}
	}
}

func TestListAllowedRootsWithRuntimeStyleServer(t *testing.T) {
	rootDir := t.TempDir()
	cfg := DefaultConfig()
	cfg.AuditLog = ""
	cfg.Roots = []RootConfig{{Name: "work", Path: rootDir, Mode: "readwrite"}}
	if err := cfg.Prepare(); err != nil {
		t.Fatal(err)
	}
	// Deliberately construct the Server the same way the old GUI runtime did.
	// CallTool must still never panic, and root discovery must remain stateless.
	srv := &Server{Config: cfg, Engine: NewWorkspaceEngine()}
	out, err := srv.CallTool("127.0.0.1:1", "list_allowed_roots", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	roots, ok := out["roots"].([]map[string]any)
	if !ok || len(roots) != 1 || roots[0]["name"] != "work" {
		t.Fatalf("unexpected root result: %#v", out)
	}
}

func TestAgentLaunchReservationInitializesNilMap(t *testing.T) {
	srv := &Server{}
	ok, wait := srv.reserveAgentLaunch("work", "job_test", false)
	if !ok || wait != 0 {
		t.Fatalf("first reservation failed: ok=%v wait=%v", ok, wait)
	}
	ok, wait = srv.reserveAgentLaunch("work", "job_test", false)
	if ok || wait <= 0 {
		t.Fatalf("duplicate reservation guard failed: ok=%v wait=%v", ok, wait)
	}
}

func TestMCPHTTPToolsListAndListAllowedRoots(t *testing.T) {
	dir := t.TempDir()
	cfg := DefaultConfig()
	cfg.AuditLog = ""
	cfg.Roots = []RootConfig{{Name: "work", Path: dir, Mode: "readwrite"}}
	if err := cfg.Prepare(); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(cfg)

	call := func(body map[string]any) map[string]any {
		t.Helper()
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/mcp", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Mcp-Protocol-Version", legacyProtocol)
		rec := httptest.NewRecorder()
		srv.HandleMCP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP %d: %s", rec.Code, rec.Body.String())
		}
		var decoded map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
			t.Fatalf("invalid JSON-RPC response: %v: %s", err, rec.Body.String())
		}
		if rpcErr, ok := decoded["error"]; ok && rpcErr != nil {
			t.Fatalf("JSON-RPC error: %#v", rpcErr)
		}
		return decoded
	}

	init := call(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": legacyProtocol, "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "regression", "version": "1"}},
	})
	if init["result"].(map[string]any)["protocolVersion"] != legacyProtocol {
		t.Fatalf("unexpected initialize result: %#v", init)
	}

	listed := call(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": map[string]any{}})
	tools := listed["result"].(map[string]any)["tools"].([]any)
	if len(tools) < 50 {
		t.Fatalf("expected Turbo/Agent tools, got %d", len(tools))
	}

	rootsCall := call(map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{"name": "list_allowed_roots", "arguments": map[string]any{}},
	})
	result := rootsCall["result"].(map[string]any)
	if isError, _ := result["isError"].(bool); isError {
		t.Fatalf("list_allowed_roots failed: %#v", result)
	}
	structured := result["structuredContent"].(map[string]any)
	roots := structured["roots"].([]any)
	if len(roots) != 1 || roots[0].(map[string]any)["name"] != "work" {
		t.Fatalf("unexpected root result: %#v", structured)
	}
}

func TestPreassignedWorkersKeepDistinctTasks(t *testing.T) {
	s, _, _ := testServer(t)
	job, err := s.toolAgentJobCreate(map[string]any{
		"root": "work", "title": "distinct",
		"tasks": []any{
			map[string]any{"title": "one", "instructions": "first"},
			map[string]any{"title": "two", "instructions": "second"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	jobID := job["job_id"].(string)
	first, err := claimAgentTask(&s.Config.Roots[0], jobID, "worker-a", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	second, err := claimAgentTask(&s.Config.Roots[0], jobID, "worker-b", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if first["task_id"] == second["task_id"] {
		t.Fatalf("workers received same task: %#v %#v", first, second)
	}
	reopened, err := s.toolAgentWorkerStart(map[string]any{"root": "work", "job_id": jobID, "worker_id": "worker-a"})
	if err != nil {
		t.Fatal(err)
	}
	if reopened["task_id"] != first["task_id"] || reopened["worker_id"] != "worker-a" {
		t.Fatalf("preassignment was not stable: first=%#v reopened=%#v", first, reopened)
	}
	if pre, _ := reopened["preassigned"].(bool); !pre {
		t.Fatalf("expected preassigned marker: %#v", reopened)
	}
}

func TestCollectDefersWhileWorkersActive(t *testing.T) {
	s, _, _ := testServer(t)
	job, err := s.toolAgentJobCreate(map[string]any{
		"root": "work", "title": "active",
		"tasks": []any{map[string]any{"title": "one", "instructions": "first"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	jobID := job["job_id"].(string)
	if _, err := claimAgentTask(&s.Config.Roots[0], jobID, "worker-a", 15*time.Minute); err != nil {
		t.Fatal(err)
	}
	out, err := s.toolAgentWorkersCollect(map[string]any{"root": "work", "job_id": jobID})
	if err != nil {
		t.Fatal(err)
	}
	if out["status"] != "workers_still_active" {
		t.Fatalf("collect should defer while worker active: %#v", out)
	}
}

func TestAgentWorkerStartSchemaExposesJobID(t *testing.T) {
	cfg := DefaultConfig()
	for _, d := range ToolDefinitions(cfg) {
		if d["name"] != "agent_worker_start" {
			continue
		}
		schemaMap, _ := d["inputSchema"].(map[string]any)
		props, _ := schemaMap["properties"].(map[string]any)
		if _, ok := props["job_id"]; !ok {
			t.Fatalf("agent_worker_start schema missing job_id: %#v", schemaMap)
		}
		return
	}
	t.Fatal("agent_worker_start tool missing")
}
