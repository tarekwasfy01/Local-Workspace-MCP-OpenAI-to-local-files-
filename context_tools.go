package main

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// toolGetContext returns a compact symbol-centric context bundle so clients can
// understand a code path without downloading whole source files repeatedly.
// It intentionally uses the lightweight in-memory index and does not claim to
// be a language-server or full semantic compiler model.
func (s *Server) toolGetContext(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	symbol := strings.TrimSpace(strArg(args, "symbol"))
	if symbol == "" {
		return nil, fmt.Errorf("symbol is required")
	}
	idx, err := s.ensureEngine().EnsureIndex(r, s.Config.Turbo.MaxIndexFileBytes, s.Config.Turbo.MaxIndexTotalBytes, false)
	if err != nil {
		return nil, err
	}

	maxDefs := intArg(args, "max_definitions", 8)
	if maxDefs < 1 || maxDefs > 32 {
		maxDefs = 8
	}
	maxRefs := intArg(args, "max_references", 40)
	if maxRefs < 1 || maxRefs > 200 {
		maxRefs = 40
	}
	maxLines := intArg(args, "max_lines_per_definition", 160)
	if maxLines < 20 || maxLines > 600 {
		maxLines = 160
	}

	type defHit struct {
		f     *IndexedFile
		index int
		exact bool
	}
	var defs []defHit
	for _, f := range idx.Files {
		for i, sym := range f.Symbols {
			if strings.EqualFold(sym.Name, symbol) || strings.Contains(strings.ToLower(sym.Name), strings.ToLower(symbol)) {
				defs = append(defs, defHit{f: f, index: i, exact: strings.EqualFold(sym.Name, symbol)})
			}
		}
	}
	sort.Slice(defs, func(i, j int) bool {
		if defs[i].exact != defs[j].exact {
			return defs[i].exact
		}
		if defs[i].f.Path == defs[j].f.Path {
			return defs[i].f.Symbols[defs[i].index].Line < defs[j].f.Symbols[defs[j].index].Line
		}
		return defs[i].f.Path < defs[j].f.Path
	})
	if len(defs) > maxDefs {
		defs = defs[:maxDefs]
	}

	definitions := make([]map[string]any, 0, len(defs))
	relatedSet := map[string]bool{}
	for _, d := range defs {
		sym := d.f.Symbols[d.index]
		lines := strings.Split(d.f.Text, "\n")
		start := sym.Line - 1
		if start < 0 {
			start = 0
		}
		end := len(lines)
		if d.index+1 < len(d.f.Symbols) {
			end = d.f.Symbols[d.index+1].Line - 1
		}
		if end-start > maxLines {
			end = start + maxLines
		}
		var b strings.Builder
		for i := start; i < end && i < len(lines); i++ {
			fmt.Fprintf(&b, "%d: %s\n", i+1, lines[i])
		}
		definitions = append(definitions, map[string]any{
			"path": d.f.Path, "symbol": sym, "exact": d.exact,
			"text": strings.TrimRight(b.String(), "\n"), "truncated": end < len(lines),
		})
		relatedSet[d.f.Path] = true
		base := strings.TrimSuffix(filepath.Base(d.f.Path), filepath.Ext(d.f.Path))
		for p := range idx.Files {
			pbase := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
			if strings.EqualFold(base, pbase) || strings.EqualFold(base+"Tests", pbase) || strings.EqualFold(base+"Test", pbase) {
				relatedSet[p] = true
			}
		}
	}

	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(symbol) + `\b`)
	references := []map[string]any{}
	testSet := map[string]bool{}
	for _, f := range idx.Files {
		if f.Text == "" {
			continue
		}
		locs := re.FindAllStringIndex(f.Text, -1)
		for _, loc := range locs {
			line, snippet := makeSnippet(f.Text, loc[0], 1)
			references = append(references, map[string]any{"path": f.Path, "line": line, "snippet": snippet})
			relatedSet[f.Path] = true
			low := strings.ToLower(f.Path)
			if strings.Contains(low, "test") || strings.HasSuffix(low, "_test.go") {
				testSet[f.Path] = true
			}
			if len(references) >= maxRefs {
				break
			}
		}
		if len(references) >= maxRefs {
			break
		}
	}

	related := make([]string, 0, len(relatedSet))
	for p := range relatedSet {
		related = append(related, p)
	}
	sort.Strings(related)
	if len(related) > 80 {
		related = related[:80]
	}
	tests := make([]string, 0, len(testSet))
	for p := range testSet {
		tests = append(tests, p)
	}
	sort.Strings(tests)

	return map[string]any{
		"symbol":        symbol,
		"definitions":   definitions,
		"references":    references,
		"related_files": related,
		"related_tests": tests,
		"note":          "Context is built from the local lightweight symbol/text index; it is intentionally compact and is not a full Roslyn/LSP semantic model.",
	}, nil
}

func (s *Server) toolCodingJobCreate(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	if err = requireWritable(s.Config, r); err != nil {
		return nil, err
	}
	goal := strings.TrimSpace(strArg(args, "goal"))
	if goal == "" {
		return nil, fmt.Errorf("goal is required")
	}
	projectPath := strArg(args, "project_path")
	workers := intArg(args, "workers", 2)
	if workers < 2 {
		workers = 2
	}
	if workers > 8 {
		workers = 8
	}

	snapshot, _ := s.toolProjectSnapshot(map[string]any{"root": r.Name, "path": projectPath})
	shared := "# Coding job\n\nGoal: " + goal + "\n\n"
	if snapshot != nil {
		shared += fmt.Sprintf("Project snapshot: project_kind=%v, suggested_build=%v, suggested_test=%v, key_files=%v\n", snapshot["project_kind"], snapshot["suggested_build"], snapshot["suggested_test"], snapshot["key_files"])
	}
	shared += "\nUse the Local Workspace MCP tools to inspect and modify the real project. Every worker owns a different task and should make concrete changes for that task. Do not duplicate another worker's role or rewrite files outside your concern unless required for correctness. Submit the final result through agent_task_submit.\n"

	templates := []AgentTaskSpec{
		{"Core implementation", "Implement the primary source-code portion of the goal in the real workspace. Inspect the existing architecture first, then make concrete production-code changes. Own the core/domain/model/service files needed for the feature. Do not edit tests, README, packaging, or UI files unless absolutely required. Run focused checks for the files you change and submit the exact changed paths."},
		{"Tests and validation", "Implement the regression/unit/integration tests required for the goal and repair test-only support code as needed. Prefer test files and fixtures; avoid editing production files owned by the Core implementation worker unless a test proves a small compatibility fix is required. Run the relevant test suite and submit exact changed paths and results."},
		{"Persistence and data paths", "Implement storage, serialization, import/export, migration, parsing, database, filesystem, or configuration parts of the goal that are applicable. Work in the corresponding persistence/data files and avoid UI/tests/core files owned by other workers unless the task cannot be completed otherwise. If the goal has no persistence concern, implement the closest independent backend/data concern instead."},
		{"CLI or GUI integration", "Implement the user-facing CLI/GUI/menu/command/binding layer required by the goal. Work primarily in UI/CLI/controller files and wire the already-existing backend interfaces rather than duplicating core logic. Avoid tests, persistence internals and unrelated core files."},
		{"Search, filtering and domain utilities", "Implement independent search/filter/statistics/query/domain-utility functionality relevant to the goal. Keep the work isolated to suitable helper/service files where possible. Do not duplicate another worker's core implementation."},
		{"Robustness and compatibility", "Implement concrete error handling, validation, edge-case, Windows/path/encoding/concurrency/compatibility fixes needed for the goal. Prefer isolated compatibility/helper files. Run focused validation and report exact changes."},
		{"Docs, packaging and release integration", "Implement README/documentation, build/release/package/config examples, licenses/notices and packaging integration needed by the goal. Do not rewrite production implementation owned by other workers. Validate the build/release metadata you touch."},
		{"Independent integration fixes", "Inspect the current worker-visible workspace state after other work has begun and implement only missing integration glue or small non-overlapping fixes required for the goal. Do not replace another worker's implementation. Run focused validation and submit exact paths."},
	}
	tasks := append([]AgentTaskSpec(nil), templates[:workers]...)
	title := strArg(args, "title")
	if title == "" {
		title = "Coding: " + goal
		if len(title) > 120 {
			title = title[:120]
		}
	}
	result, err := createAgentJob(r, title, projectPath, shared, tasks, workers)
	if err != nil {
		return nil, err
	}
	result["goal"] = goal
	result["worker_instruction"] = "Workers are preassigned distinct tasks. Each worker must enter through agent_worker_start with its job_id/worker_id, implement exactly that returned task, and finish with agent_task_submit. The main chat never implements or integrates user code; it only monitors, collects and validates. Any failed validation or integration/conflict issue must be delegated through a new coding_parallel_start job."
	return result, nil
}
