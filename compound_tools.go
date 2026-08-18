package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type fileSnapshot struct {
	path    string
	existed bool
	mode    os.FileMode
	data    []byte
}

func (s *Server) toolApplyAndValidate(args map[string]any) (map[string]any, error) {
	if !s.Config.Permissions.RunCommands {
		return nil, fmt.Errorf("run_commands permission is required for validation")
	}
	rootName := strArg(args, "root")
	r, err := s.Config.FindRoot(rootName)
	if err != nil {
		return nil, err
	}
	if err = requireWritable(s.Config, r); err != nil {
		return nil, err
	}
	ops := mapSliceArg(args, "operations")
	if len(ops) == 0 {
		return nil, fmt.Errorf("operations is required")
	}
	if len(ops) > s.Config.Turbo.MaxBatchOperations {
		return nil, fmt.Errorf("too many operations")
	}
	snapshots := map[string]fileSnapshot{}
	for _, op := range ops {
		kind := strings.ToLower(strArg(op, "kind"))
		if kind != "write" && kind != "replace" && kind != "mkdir" {
			return nil, fmt.Errorf("unsupported operation kind %q", kind)
		}
		if kind == "mkdir" {
			continue
		}
		p, er := resolvePath(r, strArg(op, "path"), false)
		if er != nil {
			return nil, er
		}
		if _, ok := snapshots[p]; ok {
			continue
		}
		info, er := os.Stat(p)
		if er == nil {
			if info.IsDir() {
				return nil, fmt.Errorf("operation path is a directory: %s", strArg(op, "path"))
			}
			b, er := os.ReadFile(p)
			if er != nil {
				return nil, er
			}
			snapshots[p] = fileSnapshot{p, true, info.Mode().Perm(), b}
		} else if os.IsNotExist(er) {
			snapshots[p] = fileSnapshot{p, false, 0644, nil}
		} else {
			return nil, er
		}
	}
	patchResult, err := s.toolPatchSet(map[string]any{"root": rootName, "operations": toAnySlice(ops)})
	if err != nil {
		return patchResult, err
	}
	wd, err := resolvePath(r, strArg(args, "path"), true)
	if err != nil {
		rollbackSnapshots(snapshots)
		return nil, err
	}
	commands := stringSliceArg(args, "validation_commands")
	if len(commands) == 0 {
		build, test, _ := detectProjectCommands(wd)
		if build != "" {
			commands = append(commands, build)
		}
		if test != "" && boolArg(args, "include_tests") {
			commands = append(commands, test)
		}
	}
	var checks []CommandResult
	if len(commands) > 0 {
		if boolArg(args, "parallel_validation") {
			checks = runParallelChecks(wd, commands, time.Duration(intArg(args, "timeout_seconds", 300))*time.Second, s.Config.Turbo.MaxParallelism)
		} else {
			for _, c := range commands {
				checks = append(checks, runLocalCommand(wd, c, time.Duration(intArg(args, "timeout_seconds", 300))*time.Second, 384<<10))
				if checks[len(checks)-1].ExitCode != 0 && !boolArg(args, "continue_on_failure") {
					break
				}
			}
		}
	}
	success := true
	for _, c := range checks {
		if c.ExitCode != 0 {
			success = false
			break
		}
	}
	rolled := false
	if !success && boolArgDefault(args, "rollback_on_failure", true) {
		rollbackSnapshots(snapshots)
		rolled = true
		s.ensureEngine().InvalidateRoot(r.Name)
	}
	return map[string]any{"success": success, "patch": patchResult, "validation": checks, "rolled_back": rolled, "git": gitStatusDiff(wd, 128<<10)}, nil
}

func boolArgDefault(a map[string]any, key string, def bool) bool {
	v, ok := a[key]
	if !ok {
		return def
	}
	b, ok := v.(bool)
	if !ok {
		return def
	}
	return b
}
func toAnySlice(ms []map[string]any) []any {
	out := make([]any, len(ms))
	for i, m := range ms {
		out[i] = m
	}
	return out
}
func rollbackSnapshots(ss map[string]fileSnapshot) {
	for _, s := range ss {
		if s.existed {
			_ = os.MkdirAll(filepath.Dir(s.path), 0755)
			_ = os.WriteFile(s.path, s.data, s.mode)
		} else {
			_ = os.Remove(s.path)
		}
	}
}

func (s *Server) toolBuildFixContext(args map[string]any) (map[string]any, error) {
	build, err := s.toolBuildProject(args, false)
	if err != nil {
		return nil, err
	}
	res, ok := build["result"].(CommandResult)
	if !ok {
		return build, nil
	}
	if res.ExitCode == 0 {
		return build, nil
	}
	r, _ := s.getRoot(args, "root")
	contexts := []map[string]any{}
	seen := map[string]bool{}
	for _, be := range res.Errors {
		if be.File == "" || seen[be.File] {
			continue
		}
		seen[be.File] = true
		p := be.File
		if filepath.IsAbs(p) {
			if rel, e := filepath.Rel(r.Canonical, p); e == nil {
				p = filepath.ToSlash(rel)
			}
		}
		abs, e := resolvePath(r, p, true)
		if e != nil {
			continue
		}
		b, e := os.ReadFile(abs)
		if e != nil || bytesContainsNUL(b) {
			continue
		}
		lines := strings.Split(string(b), "\n")
		line := be.Line
		if line < 1 {
			line = 1
		}
		lo := line - 8
		if lo < 1 {
			lo = 1
		}
		hi := line + 8
		if hi > len(lines) {
			hi = len(lines)
		}
		var sb strings.Builder
		for i := lo; i <= hi; i++ {
			fmt.Fprintf(&sb, "%d: %s\n", i, lines[i-1])
		}
		contexts = append(contexts, map[string]any{"file": p, "line": be.Line, "code": be.Code, "message": be.Message, "context": strings.TrimRight(sb.String(), "\n")})
		if len(contexts) >= 20 {
			break
		}
	}
	build["error_contexts"] = contexts
	return build, nil
}
func bytesContainsNUL(b []byte) bool {
	for _, x := range b {
		if x == 0 {
			return true
		}
	}
	return false
}
