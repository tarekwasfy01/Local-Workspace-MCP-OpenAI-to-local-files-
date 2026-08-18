package main

import (
	"os"
	"path/filepath"
	"testing"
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
