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
		{"name": "list_allowed_roots", "title": "List allowed roots", "description": "List the explicitly configured filesystem roots and whether each is read-only or read-write.", "inputSchema": schema(map[string]any{}), "annotations": rwAnnotations(true, false)},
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
		entry.OK = err == nil
		if err != nil {
			entry.Error = err.Error()
		}
		audit(s.Config, entry)
	}()

	switch name {
	case "list_allowed_roots":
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
