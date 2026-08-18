package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type candidateResult struct {
	Name       string          `json:"name"`
	Success    bool            `json:"success"`
	SetupError string          `json:"setup_error,omitempty"`
	Checks     []CommandResult `json:"checks,omitempty"`
	DurationMS int64           `json:"duration_ms"`
}

func safeCandidatePath(base, rel string) (string, error) {
	rel, err := safeRelativePath(rel)
	if err != nil {
		return "", err
	}
	p := filepath.Clean(filepath.Join(base, rel))
	if !pathWithin(base, p) {
		return "", fmt.Errorf("candidate path escapes worktree")
	}
	return p, nil
}

func applyCandidateOps(base string, ops []map[string]any) error {
	for _, op := range ops {
		kind := strings.ToLower(strArg(op, "kind"))
		p, err := safeCandidatePath(base, strArg(op, "path"))
		if err != nil {
			return err
		}
		switch kind {
		case "write":
			if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
				return err
			}
			if _, e := os.Stat(p); e == nil && !boolArg(op, "overwrite") {
				return fmt.Errorf("candidate file exists: %s", strArg(op, "path"))
			}
			if err := os.WriteFile(p, []byte(strArg(op, "content")), 0644); err != nil {
				return err
			}
		case "replace":
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			old := strArg(op, "old_text")
			if old == "" || !strings.Contains(string(b), old) {
				return fmt.Errorf("candidate old_text not found: %s", strArg(op, "path"))
			}
			dst := strings.Replace(string(b), old, strArg(op, "new_text"), 1)
			if boolArg(op, "replace_all") {
				dst = strings.ReplaceAll(string(b), old, strArg(op, "new_text"))
			}
			if err := os.WriteFile(p, []byte(dst), 0644); err != nil {
				return err
			}
		case "mkdir":
			if err := os.MkdirAll(p, 0755); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unknown candidate operation %q", kind)
		}
	}
	return nil
}

func (s *Server) toolCandidateValidate(args map[string]any) (map[string]any, error) {
	if !s.Config.Permissions.RunCommands {
		return nil, fmt.Errorf("run_commands permission is disabled")
	}
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	project, err := resolvePath(r, strArg(args, "path"), true)
	if err != nil {
		return nil, err
	}
	cands := mapSliceArg(args, "candidates")
	if len(cands) == 0 {
		return nil, fmt.Errorf("candidates is required")
	}
	if len(cands) > 8 {
		return nil, fmt.Errorf("max 8 candidates")
	}
	// Verify this is a Git worktree before spawning temporary detached worktrees.
	probe := runLocalCommand(project, "git rev-parse --show-toplevel", 20*time.Second, 16<<10)
	if probe.ExitCode != 0 {
		return nil, fmt.Errorf("candidate validation requires a Git repository: %s", strings.TrimSpace(probe.Output))
	}
	commands := stringSliceArg(args, "validation_commands")
	if len(commands) == 0 {
		b, t, _ := detectProjectCommands(project)
		if b != "" {
			commands = append(commands, b)
		}
		if t != "" && boolArg(args, "include_tests") {
			commands = append(commands, t)
		}
	}
	if len(commands) == 0 {
		return nil, fmt.Errorf("no validation command could be detected")
	}
	base := filepath.Join(appDataDir(), "candidate-worktrees", randomID("run_"))
	if err := os.MkdirAll(base, 0700); err != nil {
		return nil, err
	}
	defer os.RemoveAll(base)
	results := make([]candidateResult, len(cands))
	sem := make(chan struct{}, maxInt(1, minInt(s.Config.Turbo.MaxParallelism, 8)))
	var wg sync.WaitGroup
	for i, c := range cands {
		i, c := i, c
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			start := time.Now()
			name := strArg(c, "name")
			if name == "" {
				name = fmt.Sprintf("candidate-%d", i+1)
			}
			dir := filepath.Join(base, fmt.Sprintf("%02d-%s", i+1, sanitizeName(name)))
			create := runLocalCommand(project, "git worktree add --detach "+quoteCmd(dir)+" HEAD", 60*time.Second, 64<<10)
			if create.ExitCode != 0 {
				results[i] = candidateResult{Name: name, SetupError: create.Output, DurationMS: time.Since(start).Milliseconds()}
				return
			}
			defer func() {
				_ = runLocalCommand(project, "git worktree remove --force "+quoteCmd(dir), 30*time.Second, 32<<10)
			}()
			ops, _ := c["operations"].([]any)
			parsed := make([]map[string]any, 0, len(ops))
			for _, v := range ops {
				if m, ok := v.(map[string]any); ok {
					parsed = append(parsed, m)
				}
			}
			if err := applyCandidateOps(dir, parsed); err != nil {
				results[i] = candidateResult{Name: name, SetupError: err.Error(), DurationMS: time.Since(start).Milliseconds()}
				return
			}
			checks := runParallelChecks(dir, commands, time.Duration(intArg(args, "timeout_seconds", 300))*time.Second, minInt(len(commands), s.Config.Turbo.MaxParallelism))
			ok := true
			for _, x := range checks {
				if x.ExitCode != 0 {
					ok = false
				}
			}
			results[i] = candidateResult{Name: name, Success: ok, Checks: checks, DurationMS: time.Since(start).Milliseconds()}
		}()
	}
	wg.Wait()
	recommended := ""
	bestWarnings := int(^uint(0) >> 1)
	for _, cr := range results {
		if !cr.Success {
			continue
		}
		w := 0
		for _, ck := range cr.Checks {
			w += len(ck.Warnings)
		}
		if recommended == "" || w < bestWarnings {
			recommended = cr.Name
			bestWarnings = w
		}
	}
	return map[string]any{"results": results, "recommended": recommended, "note": "Each candidate was validated in an isolated temporary Git worktree; the original workspace was not modified."}, nil
}

func sanitizeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "candidate"
	}
	return b.String()
}

func (s *Server) toolAffectedTests(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	changed := stringSliceArg(args, "changed_files")
	if len(changed) == 0 {
		wd, er := resolvePath(r, strArg(args, "path"), true)
		if er != nil {
			return nil, er
		}
		g := gitStatusDiff(wd, 64<<10)
		status, _ := g["status"].(string)
		for _, line := range strings.Split(status, "\n") {
			if len(line) > 3 {
				changed = append(changed, strings.TrimSpace(line[3:]))
			}
		}
	}
	idx, err := s.ensureEngine().EnsureIndex(r, s.Config.Turbo.MaxIndexFileBytes, s.Config.Turbo.MaxIndexTotalBytes, false)
	if err != nil {
		return nil, err
	}
	keys := map[string]bool{}
	for _, p := range changed {
		base := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
		if len(base) >= 3 {
			keys[strings.ToLower(base)] = true
		}
		if f := idx.Files[filepath.ToSlash(p)]; f != nil {
			for _, sym := range f.Symbols {
				if len(sym.Name) >= 3 {
					keys[strings.ToLower(sym.Name)] = true
				}
			}
		}
	}
	type hit struct {
		path  string
		score int
	}
	var hits []hit
	for _, f := range idx.Files {
		lowp := strings.ToLower(f.Path)
		if !(strings.Contains(lowp, "test") || strings.HasSuffix(lowp, "_test.go")) {
			continue
		}
		score := 0
		for k := range keys {
			if strings.Contains(strings.ToLower(f.Text), k) || strings.Contains(lowp, k) {
				score++
			}
		}
		if score > 0 {
			hits = append(hits, hit{f.Path, score})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].score == hits[j].score {
			return hits[i].path < hits[j].path
		}
		return hits[i].score > hits[j].score
	})
	out := make([]map[string]any, 0, len(hits))
	for _, h := range hits {
		out = append(out, map[string]any{"path": h.path, "score": h.score})
	}
	if len(out) > 100 {
		out = out[:100]
	}
	return map[string]any{"changed_files": changed, "candidate_tests": out, "count": len(out)}, nil
}
