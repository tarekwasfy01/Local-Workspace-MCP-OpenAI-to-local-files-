package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

func stringSliceArg(args map[string]any, key string) []string {
	raw, ok := args[key].([]any)
	if !ok {
		if s, ok := args[key].([]string); ok {
			return s
		}
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

func mapSliceArg(args map[string]any, key string) []map[string]any {
	raw, ok := args[key].([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(raw))
	for _, v := range raw {
		if m, ok := v.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func (s *Server) ensureEngine() *WorkspaceEngine {
	if s.Engine == nil {
		s.Engine = NewWorkspaceEngine()
	}
	return s.Engine
}

func (s *Server) toolWorkspaceIndex(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	force := boolArg(args, "refresh")
	start := time.Now()
	idx, err := s.ensureEngine().EnsureIndex(r, s.Config.Turbo.MaxIndexFileBytes, s.Config.Turbo.MaxIndexTotalBytes, force)
	if err != nil {
		return nil, err
	}
	return map[string]any{"root": r.Name, "file_count": idx.FileCount, "indexed_text_bytes": idx.IndexedText, "built_at": idx.BuiltAt, "duration_ms": time.Since(start).Milliseconds(), "dirty": idx.Dirty.Load()}, nil
}

type searchHit struct {
	Path    string
	Score   int
	Line    int
	Snippet string
	Symbols []CodeSymbol
}

func makeSnippet(text string, pos, context int) (int, string) {
	if context <= 0 {
		context = 2
	}
	if pos < 0 {
		pos = 0
	}
	line := 1 + strings.Count(text[:minInt(pos, len(text))], "\n")
	lines := strings.Split(text, "\n")
	lo := line - 1 - context
	if lo < 0 {
		lo = 0
	}
	hi := line + context
	if hi > len(lines) {
		hi = len(lines)
	}
	var b strings.Builder
	for i := lo; i < hi; i++ {
		fmt.Fprintf(&b, "%d: %s\n", i+1, lines[i])
	}
	return line, strings.TrimRight(b.String(), "\n")
}
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (s *Server) searchIndex(root *RootConfig, queries, extensions []string, max int) ([]searchHit, error) {
	idx, err := s.ensureEngine().EnsureIndex(root, s.Config.Turbo.MaxIndexFileBytes, s.Config.Turbo.MaxIndexTotalBytes, false)
	if err != nil {
		return nil, err
	}
	if max <= 0 || max > 200 {
		max = 40
	}
	exts := map[string]bool{}
	for _, x := range extensions {
		if !strings.HasPrefix(x, ".") {
			x = "." + x
		}
		exts[strings.ToLower(x)] = true
	}
	qs := make([]string, 0, len(queries))
	for _, q := range queries {
		q = strings.ToLower(strings.TrimSpace(q))
		if q != "" {
			qs = append(qs, q)
		}
	}
	if len(qs) == 0 {
		return nil, fmt.Errorf("at least one query is required")
	}
	hits := make([]searchHit, 0)
	for _, f := range idx.Files {
		if len(exts) > 0 && !exts[strings.ToLower(filepath.Ext(f.Path))] {
			continue
		}
		pathLow := strings.ToLower(f.Path)
		score := 0
		first := -1
		matched := true
		for _, q := range qs {
			local := 0
			if strings.Contains(pathLow, q) {
				local += 25
			}
			for _, sym := range f.Symbols {
				n := strings.ToLower(sym.Name)
				if n == q {
					local += 80
				} else if strings.Contains(n, q) {
					local += 45
				}
			}
			if f.Lower != "" {
				if p := strings.Index(f.Lower, q); p >= 0 {
					local += 10 + minInt(strings.Count(f.Lower, q), 10)*2
					if first < 0 {
						first = p
					}
				}
			}
			if local == 0 {
				matched = false
				break
			}
			score += local
		}
		if !matched {
			continue
		}
		line, snip := 0, ""
		if first >= 0 && f.Text != "" {
			line, snip = makeSnippet(f.Text, first, 2)
		}
		hits = append(hits, searchHit{Path: f.Path, Score: score, Line: line, Snippet: snip, Symbols: f.Symbols})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score == hits[j].Score {
			return hits[i].Path < hits[j].Path
		}
		return hits[i].Score > hits[j].Score
	})
	if len(hits) > max {
		hits = hits[:max]
	}
	return hits, nil
}

func (s *Server) toolSmartSearch(args map[string]any) (map[string]any, error) {
	if !s.Config.Permissions.Read {
		return nil, fmt.Errorf("read permission is disabled")
	}
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	queries := stringSliceArg(args, "queries")
	if len(queries) == 0 {
		q := strArg(args, "query")
		if q != "" {
			queries = []string{q}
		}
	}
	hits, err := s.searchIndex(r, queries, stringSliceArg(args, "extensions"), intArg(args, "max_results", 40))
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(hits))
	for _, h := range hits {
		out = append(out, map[string]any{"path": h.Path, "score": h.Score, "line": h.Line, "snippet": h.Snippet})
	}
	return map[string]any{"results": out, "count": len(out), "index": s.ensureEngine().IndexStats(r.Name)}, nil
}

func (s *Server) toolProjectSearchRead(args map[string]any) (map[string]any, error) {
	if !s.Config.Permissions.Read {
		return nil, fmt.Errorf("read permission is disabled")
	}
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	hits, err := s.searchIndex(r, stringSliceArg(args, "queries"), stringSliceArg(args, "extensions"), intArg(args, "max_files", 20))
	if err != nil {
		return nil, err
	}
	maxPer := intArg(args, "max_bytes_per_file", 128<<10)
	if maxPer < 1024 {
		maxPer = 1024
	}
	if int64(maxPer) > s.Config.MaxReadBytes {
		maxPer = int(s.Config.MaxReadBytes)
	}
	files := make([]map[string]any, len(hits))
	workers := s.Config.Turbo.MaxParallelism
	if workers <= 0 {
		workers = 8
	}
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i, h := range hits {
		i, h := i, h
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			p, er := resolvePath(r, h.Path, true)
			if er != nil {
				files[i] = map[string]any{"path": h.Path, "error": er.Error()}
				return
			}
			b, er := os.ReadFile(p)
			if er != nil {
				files[i] = map[string]any{"path": h.Path, "error": er.Error()}
				return
			}
			tr := len(b) > maxPer
			if tr {
				b = b[:maxPer]
			}
			if bytes.Contains(b, []byte{0}) {
				files[i] = map[string]any{"path": h.Path, "binary": true}
				return
			}
			files[i] = map[string]any{"path": h.Path, "score": h.Score, "text": string(b), "truncated": tr}
		}()
	}
	wg.Wait()
	return map[string]any{"files": files, "count": len(files)}, nil
}

func (s *Server) toolReadFiles(args map[string]any) (map[string]any, error) {
	if !s.Config.Permissions.Read {
		return nil, fmt.Errorf("read permission is disabled")
	}
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	paths := stringSliceArg(args, "paths")
	if len(paths) == 0 {
		return nil, fmt.Errorf("paths is required")
	}
	if len(paths) > 64 {
		return nil, fmt.Errorf("maximum 64 paths")
	}
	limit := intArg(args, "limit_bytes_per_file", int(s.Config.MaxReadBytes))
	if int64(limit) > s.Config.MaxReadBytes {
		limit = int(s.Config.MaxReadBytes)
	}
	enc := strArg(args, "encoding")
	if enc == "" {
		enc = "text"
	}
	out := make([]map[string]any, len(paths))
	sem := make(chan struct{}, maxInt(1, minInt(s.Config.Turbo.MaxParallelism, 32)))
	var wg sync.WaitGroup
	for i, pth := range paths {
		i, pth := i, pth
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			v, e := s.toolRead(map[string]any{"root": r.Name, "path": pth, "encoding": enc, "limit_bytes": float64(limit)})
			if e != nil {
				out[i] = map[string]any{"path": pth, "error": e.Error()}
			} else {
				out[i] = v
			}
		}()
	}
	wg.Wait()
	return map[string]any{"files": out, "count": len(out)}, nil
}
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (s *Server) toolWriteFiles(args map[string]any) (map[string]any, error) {
	items := mapSliceArg(args, "files")
	if len(items) == 0 {
		return nil, fmt.Errorf("files is required")
	}
	if len(items) > s.Config.Turbo.MaxBatchOperations {
		return nil, fmt.Errorf("too many files; max %d", s.Config.Turbo.MaxBatchOperations)
	}
	root := strArg(args, "root")
	results := make([]map[string]any, len(items))
	for i, it := range items {
		a := map[string]any{"root": root, "path": strArg(it, "path"), "content": strArg(it, "content"), "overwrite": boolArg(it, "overwrite")}
		v, e := s.toolWrite(a)
		if e != nil {
			return map[string]any{"results": results, "failed_index": i}, e
		}
		results[i] = v
	}
	if r, e := s.Config.FindRoot(root); e == nil {
		s.ensureEngine().InvalidateRoot(r.Name)
	}
	return map[string]any{"results": results, "count": len(results)}, nil
}

func (s *Server) toolReplaceMany(args map[string]any) (map[string]any, error) {
	edits := mapSliceArg(args, "edits")
	if len(edits) == 0 {
		return nil, fmt.Errorf("edits is required")
	}
	if len(edits) > s.Config.Turbo.MaxBatchOperations {
		return nil, fmt.Errorf("too many edits")
	}
	root := strArg(args, "root")
	r, err := s.Config.FindRoot(root)
	if err != nil {
		return nil, err
	}
	if err = requireWritable(s.Config, r); err != nil {
		return nil, err
	}
	type prepared struct {
		path              string
		mode              os.FileMode
		original, updated []byte
		replacements      int
		backup            string
	}
	ps := make([]prepared, 0, len(edits))
	for _, ed := range edits {
		p, er := resolvePath(r, strArg(ed, "path"), true)
		if er != nil {
			return nil, er
		}
		info, er := os.Stat(p)
		if er != nil || info.IsDir() {
			return nil, fmt.Errorf("invalid edit path %s", strArg(ed, "path"))
		}
		b, er := os.ReadFile(p)
		if er != nil {
			return nil, er
		}
		old := strArg(ed, "old_text")
		if old == "" {
			return nil, fmt.Errorf("old_text must not be empty")
		}
		cnt := strings.Count(string(b), old)
		if cnt == 0 {
			return nil, fmt.Errorf("old_text not found in %s", strArg(ed, "path"))
		}
		n := 1
		dst := strings.Replace(string(b), old, strArg(ed, "new_text"), 1)
		if boolArg(ed, "replace_all") {
			n = cnt
			dst = strings.ReplaceAll(string(b), old, strArg(ed, "new_text"))
		}
		if int64(len(dst)) > s.Config.MaxWriteBytes {
			return nil, fmt.Errorf("result exceeds max_write_bytes: %s", strArg(ed, "path"))
		}
		ps = append(ps, prepared{p, info.Mode().Perm(), b, []byte(dst), n, ""})
	}
	written := 0
	rollback := func() {
		for i := written - 1; i >= 0; i-- {
			_ = os.WriteFile(ps[i].path, ps[i].original, ps[i].mode)
		}
	}
	for i := range ps {
		if s.Config.BackupBeforeOverwrite {
			b, e := backupFile(ps[i].path)
			if e != nil {
				rollback()
				return nil, e
			}
			ps[i].backup = b
		}
		if e := os.WriteFile(ps[i].path, ps[i].updated, ps[i].mode); e != nil {
			rollback()
			return nil, e
		}
		written++
	}
	s.ensureEngine().InvalidateRoot(r.Name)
	out := make([]map[string]any, 0, len(ps))
	for _, p := range ps {
		x := map[string]any{"path": filepath.ToSlash(relDisplay(r, p.path)), "replacements": p.replacements}
		if p.backup != "" {
			x["backup_path"] = filepath.ToSlash(relDisplay(r, p.backup))
		}
		out = append(out, x)
	}
	return map[string]any{"results": out, "transactional": true}, nil
}

func (s *Server) toolPatchSet(args map[string]any) (map[string]any, error) {
	ops := mapSliceArg(args, "operations")
	if len(ops) == 0 {
		return nil, fmt.Errorf("operations is required")
	}
	if len(ops) > s.Config.Turbo.MaxBatchOperations {
		return nil, fmt.Errorf("too many operations")
	}
	root := strArg(args, "root")
	results := []map[string]any{}
	// Operations are intentionally explicit instead of accepting arbitrary unified-diff parsing.
	for i, op := range ops {
		kind := strings.ToLower(strArg(op, "kind"))
		var v map[string]any
		var e error
		switch kind {
		case "replace":
			v, e = s.toolReplace(map[string]any{"root": root, "path": strArg(op, "path"), "old_text": strArg(op, "old_text"), "new_text": strArg(op, "new_text"), "replace_all": boolArg(op, "replace_all")})
		case "write":
			v, e = s.toolWrite(map[string]any{"root": root, "path": strArg(op, "path"), "content": strArg(op, "content"), "overwrite": boolArg(op, "overwrite")})
		case "mkdir":
			v, e = s.toolMkdir(map[string]any{"root": root, "path": strArg(op, "path")})
		default:
			return nil, fmt.Errorf("operation %d has unknown kind %q", i, kind)
		}
		if e != nil {
			return map[string]any{"results": results, "failed_index": i}, e
		}
		results = append(results, v)
	}
	if r, e := s.Config.FindRoot(root); e == nil {
		s.ensureEngine().InvalidateRoot(r.Name)
	}
	return map[string]any{"results": results, "count": len(results)}, nil
}

func (s *Server) toolBatchCalls(remote string, args map[string]any) (map[string]any, error) {
	calls := mapSliceArg(args, "calls")
	if len(calls) == 0 {
		return nil, fmt.Errorf("calls is required")
	}
	max := s.Config.Turbo.MaxBatchOperations
	if max <= 0 {
		max = 32
	}
	if len(calls) > max {
		return nil, fmt.Errorf("too many calls; max %d", max)
	}
	parallel := boolArg(args, "parallel")
	results := make([]map[string]any, len(calls))
	run := func(i int, c map[string]any) {
		name := strArg(c, "name")
		if name == "batch_tools" {
			results[i] = map[string]any{"error": "nested batch_tools is not allowed"}
			return
		}
		a, _ := c["arguments"].(map[string]any)
		v, e := s.CallTool(remote, name, a)
		if e != nil {
			results[i] = map[string]any{"name": name, "error": e.Error()}
		} else {
			results[i] = map[string]any{"name": name, "result": v}
		}
	}
	if parallel {
		sem := make(chan struct{}, maxInt(1, minInt(s.Config.Turbo.MaxParallelism, 16)))
		var wg sync.WaitGroup
		for i, c := range calls {
			i, c := i, c
			wg.Add(1)
			go func() { defer wg.Done(); sem <- struct{}{}; defer func() { <-sem }(); run(i, c) }()
		}
		wg.Wait()
	} else {
		for i, c := range calls {
			run(i, c)
		}
	}
	return map[string]any{"results": results, "parallel": parallel}, nil
}

func (s *Server) toolFindSymbol(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(strArg(args, "symbol")))
	if q == "" {
		return nil, fmt.Errorf("symbol is required")
	}
	idx, err := s.ensureEngine().EnsureIndex(r, s.Config.Turbo.MaxIndexFileBytes, s.Config.Turbo.MaxIndexTotalBytes, false)
	if err != nil {
		return nil, err
	}
	res := []map[string]any{}
	for _, f := range idx.Files {
		for _, sym := range f.Symbols {
			n := strings.ToLower(sym.Name)
			if n == q || strings.Contains(n, q) {
				res = append(res, map[string]any{"path": f.Path, "name": sym.Name, "kind": sym.Kind, "line": sym.Line, "exact": n == q})
			}
		}
	}
	sort.Slice(res, func(i, j int) bool {
		ei, _ := res[i]["exact"].(bool)
		ej, _ := res[j]["exact"].(bool)
		if ei != ej {
			return ei
		}
		return fmt.Sprint(res[i]["path"]) < fmt.Sprint(res[j]["path"])
	})
	if len(res) > 100 {
		res = res[:100]
	}
	return map[string]any{"matches": res, "count": len(res)}, nil
}

func (s *Server) toolReadSymbol(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	path := strArg(args, "path")
	name := strings.ToLower(strArg(args, "symbol"))
	if name == "" {
		return nil, fmt.Errorf("symbol is required")
	}
	idx, err := s.ensureEngine().EnsureIndex(r, s.Config.Turbo.MaxIndexFileBytes, s.Config.Turbo.MaxIndexTotalBytes, false)
	if err != nil {
		return nil, err
	}
	var target *IndexedFile
	var si int = -1
	for _, f := range idx.Files {
		if path != "" && !strings.EqualFold(f.Path, path) {
			continue
		}
		for i, sym := range f.Symbols {
			if strings.EqualFold(sym.Name, name) {
				target = f
				si = i
				break
			}
		}
		if target != nil {
			break
		}
	}
	if target == nil {
		return nil, fmt.Errorf("symbol not found in indexed source")
	}
	if target.Text == "" {
		return nil, fmt.Errorf("symbol file is not cached as text")
	}
	lines := strings.Split(target.Text, "\n")
	start := target.Symbols[si].Line - 1
	end := len(lines)
	if si+1 < len(target.Symbols) {
		end = target.Symbols[si+1].Line - 1
	}
	maxLines := intArg(args, "max_lines", 240)
	if maxLines <= 0 || maxLines > 1000 {
		maxLines = 240
	}
	if end-start > maxLines {
		end = start + maxLines
	}
	var b strings.Builder
	for i := start; i < end && i < len(lines); i++ {
		fmt.Fprintf(&b, "%d: %s\n", i+1, lines[i])
	}
	return map[string]any{"path": target.Path, "symbol": target.Symbols[si], "text": strings.TrimRight(b.String(), "\n"), "truncated": end < len(lines)}, nil
}

func (s *Server) toolFindReferences(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	sym := strings.TrimSpace(strArg(args, "symbol"))
	if sym == "" {
		return nil, fmt.Errorf("symbol is required")
	}
	idx, err := s.ensureEngine().EnsureIndex(r, s.Config.Turbo.MaxIndexFileBytes, s.Config.Turbo.MaxIndexTotalBytes, false)
	if err != nil {
		return nil, err
	}
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(sym) + `\b`)
	res := []map[string]any{}
	max := intArg(args, "max_results", 100)
	if max <= 0 || max > 500 {
		max = 100
	}
	for _, f := range idx.Files {
		if f.Text == "" {
			continue
		}
		locs := re.FindAllStringIndex(f.Text, -1)
		for _, loc := range locs {
			line, sn := makeSnippet(f.Text, loc[0], 1)
			res = append(res, map[string]any{"path": f.Path, "line": line, "snippet": sn})
			if len(res) >= max {
				return map[string]any{"references": res, "count": len(res), "truncated": true}, nil
			}
		}
	}
	return map[string]any{"references": res, "count": len(res), "truncated": false}, nil
}

func (s *Server) toolSessionOpen(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	idx, err := s.ensureEngine().EnsureIndex(r, s.Config.Turbo.MaxIndexFileBytes, s.Config.Turbo.MaxIndexTotalBytes, boolArg(args, "refresh"))
	if err != nil {
		return nil, err
	}
	path := filepath.ToSlash(strings.TrimPrefix(filepath.Clean(strArg(args, "path")), "./"))
	if path == "." {
		path = ""
	}
	base := map[string]string{}
	for p, f := range idx.Files {
		if path == "" || p == path || strings.HasPrefix(p, path+"/") {
			base[p] = f.SHA256
		}
	}
	sess := &WorkspaceSession{ID: randomID("session_"), Root: r.Name, Path: path, CreatedAt: time.Now(), Baseline: base}
	e := s.ensureEngine()
	e.mu.Lock()
	e.sessions[sess.ID] = sess
	e.mu.Unlock()
	return map[string]any{"session_id": sess.ID, "root": r.Name, "path": path, "tracked_files": len(base), "created_at": sess.CreatedAt}, nil
}

func (s *Server) toolChangesSince(args map[string]any) (map[string]any, error) {
	id := strArg(args, "session_id")
	e := s.ensureEngine()
	e.mu.RLock()
	sess := e.sessions[id]
	e.mu.RUnlock()
	if sess == nil {
		return nil, fmt.Errorf("unknown session_id")
	}
	r, err := s.Config.FindRoot(sess.Root)
	if err != nil {
		return nil, err
	}
	idx, err := e.EnsureIndex(r, s.Config.Turbo.MaxIndexFileBytes, s.Config.Turbo.MaxIndexTotalBytes, true)
	if err != nil {
		return nil, err
	}
	cur := map[string]string{}
	for p, f := range idx.Files {
		if sess.Path == "" || p == sess.Path || strings.HasPrefix(p, sess.Path+"/") {
			cur[p] = f.SHA256
		}
	}
	added, modified, deleted := []string{}, []string{}, []string{}
	for p, h := range cur {
		old, ok := sess.Baseline[p]
		if !ok {
			added = append(added, p)
		} else if old != h {
			modified = append(modified, p)
		}
	}
	for p := range sess.Baseline {
		if _, ok := cur[p]; !ok {
			deleted = append(deleted, p)
		}
	}
	sort.Strings(added)
	sort.Strings(modified)
	sort.Strings(deleted)
	return map[string]any{"session_id": id, "added": added, "modified": modified, "deleted": deleted, "changed_count": len(added) + len(modified) + len(deleted)}, nil
}

func (s *Server) toolProjectSnapshot(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	wd, err := resolvePath(r, strArg(args, "path"), true)
	if err != nil {
		return nil, err
	}
	st, _ := os.Stat(wd)
	if st == nil || !st.IsDir() {
		return nil, fmt.Errorf("path must be a directory")
	}
	build, test, kind := detectProjectCommands(wd)
	idx, idxErr := s.ensureEngine().EnsureIndex(r, s.Config.Turbo.MaxIndexFileBytes, s.Config.Turbo.MaxIndexTotalBytes, false)
	snap := map[string]any{"root": r.Name, "path": filepath.ToSlash(relDisplay(r, wd)), "project_kind": kind, "suggested_build": build, "suggested_test": test, "key_files": projectKeyFiles(wd, 80), "git": gitStatusDiff(wd, 128<<10)}
	if idxErr == nil {
		snap["index"] = map[string]any{"file_count": idx.FileCount, "indexed_text_bytes": idx.IndexedText, "built_at": idx.BuiltAt}
	}
	return snap, nil
}

func (s *Server) toolBuildProject(args map[string]any, test bool) (map[string]any, error) {
	if !s.Config.Permissions.RunCommands {
		return nil, fmt.Errorf("run_commands permission is disabled")
	}
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	wd, err := resolvePath(r, strArg(args, "path"), true)
	if err != nil {
		return nil, err
	}
	build, testCmd, kind := detectProjectCommands(wd)
	cmd := strArg(args, "command")
	if cmd == "" {
		if test {
			cmd = testCmd
		} else {
			cmd = build
		}
	}
	if cmd == "" {
		return nil, fmt.Errorf("could not auto-detect command; provide command")
	}
	timeout := time.Duration(intArg(args, "timeout_seconds", 300)) * time.Second
	if timeout > 30*time.Minute {
		timeout = 30 * time.Minute
	}
	res := runLocalCommand(wd, cmd, timeout, 512<<10)
	return map[string]any{"project_kind": kind, "result": res, "success": res.ExitCode == 0, "error_count": len(res.Errors), "warning_count": len(res.Warnings)}, nil
}

func (s *Server) toolGitStatusDiff(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	wd, err := resolvePath(r, strArg(args, "path"), true)
	if err != nil {
		return nil, err
	}
	return gitStatusDiff(wd, intArg(args, "max_bytes", 256<<10)), nil
}
func (s *Server) toolParallelChecks(args map[string]any) (map[string]any, error) {
	if !s.Config.Permissions.RunCommands {
		return nil, fmt.Errorf("run_commands permission is disabled")
	}
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	wd, err := resolvePath(r, strArg(args, "path"), true)
	if err != nil {
		return nil, err
	}
	cmds := stringSliceArg(args, "commands")
	if len(cmds) == 0 {
		return nil, fmt.Errorf("commands is required")
	}
	if len(cmds) > 16 {
		return nil, fmt.Errorf("max 16 commands")
	}
	res := runParallelChecks(wd, cmds, time.Duration(intArg(args, "timeout_seconds", 300))*time.Second, s.Config.Turbo.MaxParallelism)
	ok := true
	for _, x := range res {
		if x.ExitCode != 0 {
			ok = false
		}
	}
	return map[string]any{"success": ok, "results": res}, nil
}

func (s *Server) toolShellStart(args map[string]any) (map[string]any, error) {
	if !s.Config.Permissions.RunCommands {
		return nil, fmt.Errorf("run_commands permission is disabled")
	}
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	wd, err := resolvePath(r, strArg(args, "path"), true)
	if err != nil {
		return nil, err
	}
	sh, err := s.ensureEngine().shells.Start(r.Name, wd)
	if err != nil {
		return nil, err
	}
	return map[string]any{"session_id": sh.ID, "root": r.Name, "path": filepath.ToSlash(relDisplay(r, wd))}, nil
}
func (s *Server) toolShellExec(args map[string]any) (map[string]any, error) {
	if !s.Config.Permissions.RunCommands {
		return nil, fmt.Errorf("run_commands permission is disabled")
	}
	out, err := s.ensureEngine().shells.Exec(strArg(args, "session_id"), strArg(args, "command"), time.Duration(intArg(args, "timeout_seconds", 120))*time.Second)
	if err != nil {
		return map[string]any{"output": out}, err
	}
	return map[string]any{"output": out}, nil
}
func (s *Server) toolShellStop(args map[string]any) (map[string]any, error) {
	err := s.ensureEngine().shells.Stop(strArg(args, "session_id"))
	return map[string]any{"stopped": err == nil}, err
}
