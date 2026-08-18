package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type CodeSymbol struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Line int    `json:"line"`
}

type IndexedFile struct {
	Path      string       `json:"path"`
	Size      int64        `json:"size"`
	ModUnixNS int64        `json:"mod_unix_ns"`
	SHA256    string       `json:"sha256"`
	Text      string       `json:"-"`
	Lower     string       `json:"-"`
	Symbols   []CodeSymbol `json:"symbols,omitempty"`
}

type RootIndex struct {
	RootName    string                  `json:"root"`
	RootPath    string                  `json:"-"`
	BuiltAt     time.Time               `json:"built_at"`
	Files       map[string]*IndexedFile `json:"-"`
	IndexedText int64                   `json:"indexed_text_bytes"`
	FileCount   int                     `json:"file_count"`
	Dirty       atomic.Bool             `json:"-"`
}

type WorkspaceSession struct {
	ID        string            `json:"id"`
	Root      string            `json:"root"`
	Path      string            `json:"path"`
	CreatedAt time.Time         `json:"created_at"`
	Baseline  map[string]string `json:"-"`
}

type WorkspaceEngine struct {
	mu       sync.RWMutex
	indexes  map[string]*RootIndex
	sessions map[string]*WorkspaceSession
	shells   *ShellSessionManager
	watchMu  sync.Mutex
	watched  map[string]bool
}

func NewWorkspaceEngine() *WorkspaceEngine {
	return &WorkspaceEngine{
		indexes:  make(map[string]*RootIndex),
		sessions: make(map[string]*WorkspaceSession),
		shells:   NewShellSessionManager(),
		watched:  make(map[string]bool),
	}
}

var sourceExtensions = map[string]bool{
	".cs": true, ".xaml": true, ".csproj": true, ".sln": true, ".slnx": true,
	".go": true, ".py": true, ".js": true, ".ts": true, ".tsx": true, ".jsx": true,
	".c": true, ".h": true, ".cpp": true, ".hpp": true, ".cc": true, ".hh": true,
	".java": true, ".kt": true, ".rs": true, ".swift": true, ".rb": true, ".php": true,
	".xml": true, ".json": true, ".yaml": true, ".yml": true, ".toml": true,
	".md": true, ".txt": true, ".ps1": true, ".bat": true, ".cmd": true, ".sh": true,
	".props": true, ".targets": true, ".gradle": true, ".cmake": true,
}

var ignoredIndexDirs = map[string]bool{
	".git": true, ".svn": true, ".hg": true, "node_modules": true,
	"bin": true, "obj": true, ".vs": true, ".idea": true, ".venv": true, "venv": true,
	"packages": true, "dist": true, "artifacts": true, "target": true, "__pycache__": true,
	".mcp-agents": true,
}

func indexablePath(path string, d os.DirEntry) bool {
	if d.IsDir() {
		return !ignoredIndexDirs[strings.ToLower(d.Name())]
	}
	ext := strings.ToLower(filepath.Ext(path))
	if sourceExtensions[ext] {
		return true
	}
	base := strings.ToLower(filepath.Base(path))
	return base == "dockerfile" || base == "makefile" || base == "license"
}

func (e *WorkspaceEngine) InvalidateRoot(rootName string) {
	e.mu.RLock()
	idx := e.indexes[strings.ToLower(rootName)]
	e.mu.RUnlock()
	if idx != nil {
		idx.Dirty.Store(true)
	}
}

func (e *WorkspaceEngine) UpdateFile(root *RootConfig, absPath string, maxFileBytes int64) {
	e.mu.RLock()
	idx := e.indexes[strings.ToLower(root.Name)]
	e.mu.RUnlock()
	if idx == nil {
		return
	}
	rel := filepath.ToSlash(relDisplay(root, absPath))
	info, err := os.Stat(absPath)
	if err != nil || info.IsDir() {
		e.mu.Lock()
		delete(idx.Files, rel)
		idx.FileCount = len(idx.Files)
		e.mu.Unlock()
		return
	}
	f := buildIndexedFile(absPath, rel, info, maxFileBytes)
	if f == nil {
		return
	}
	e.mu.Lock()
	idx.Files[rel] = f
	idx.FileCount = len(idx.Files)
	idx.BuiltAt = time.Now()
	e.mu.Unlock()
}

func (e *WorkspaceEngine) EnsureIndex(root *RootConfig, maxFileBytes, maxTotalBytes int64, force bool) (*RootIndex, error) {
	key := strings.ToLower(root.Name)
	e.mu.RLock()
	existing := e.indexes[key]
	e.mu.RUnlock()
	if existing != nil && !force && !existing.Dirty.Load() {
		return existing, nil
	}
	return e.BuildIndex(root, maxFileBytes, maxTotalBytes)
}

func (e *WorkspaceEngine) BuildIndex(root *RootConfig, maxFileBytes, maxTotalBytes int64) (*RootIndex, error) {
	if maxFileBytes <= 0 {
		maxFileBytes = 2 << 20
	}
	if maxTotalBytes <= 0 {
		maxTotalBytes = 256 << 20
	}
	var paths []string
	err := filepath.WalkDir(root.Canonical, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && path != root.Canonical && !indexablePath(path, d) {
			return filepath.SkipDir
		}
		if d.IsDir() || !indexablePath(path, d) {
			return nil
		}
		paths = append(paths, path)
		return nil
	})
	if err != nil {
		return nil, err
	}

	workers := runtime.NumCPU()
	if workers < 4 {
		workers = 4
	}
	if workers > 32 {
		workers = 32
	}
	jobs := make(chan string, workers*2)
	results := make(chan *IndexedFile, workers*2)
	var wg sync.WaitGroup
	var indexedBytes atomic.Int64
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				info, err := os.Stat(p)
				if err != nil || info.IsDir() {
					continue
				}
				rel := filepath.ToSlash(relDisplay(root, p))
				current := indexedBytes.Load()
				textBudget := maxFileBytes
				if current >= maxTotalBytes {
					textBudget = 0
				}
				f := buildIndexedFile(p, rel, info, textBudget)
				if f != nil {
					if f.Text != "" {
						indexedBytes.Add(int64(len(f.Text)))
					}
					results <- f
				}
			}
		}()
	}
	go func() {
		for _, p := range paths {
			jobs <- p
		}
		close(jobs)
		wg.Wait()
		close(results)
	}()

	files := make(map[string]*IndexedFile, len(paths))
	for f := range results {
		files[f.Path] = f
	}
	idx := &RootIndex{RootName: root.Name, RootPath: root.Canonical, BuiltAt: time.Now(), Files: files, IndexedText: indexedBytes.Load(), FileCount: len(files)}
	idx.Dirty.Store(false)
	e.mu.Lock()
	e.indexes[strings.ToLower(root.Name)] = idx
	e.mu.Unlock()
	e.startRootWatcher(root)
	return idx, nil
}

func buildIndexedFile(path, rel string, info os.FileInfo, maxTextBytes int64) *IndexedFile {
	f := &IndexedFile{Path: rel, Size: info.Size(), ModUnixNS: info.ModTime().UnixNano()}
	if info.Size() < 0 {
		return f
	}
	// Always hash smaller source files. For very large files use metadata hash to keep indexing fast.
	if info.Size() <= 16<<20 {
		b, err := os.ReadFile(path)
		if err == nil {
			h := sha256.Sum256(b)
			f.SHA256 = hex.EncodeToString(h[:])
			if maxTextBytes > 0 && int64(len(b)) <= maxTextBytes && !bytes.Contains(b, []byte{0}) {
				f.Text = string(b)
				f.Lower = strings.ToLower(f.Text)
				f.Symbols = extractSymbols(rel, f.Text)
			}
			return f
		}
	}
	meta := fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
	h := sha256.Sum256([]byte(meta))
	f.SHA256 = hex.EncodeToString(h[:])
	return f
}

var (
	csTypeRe   = regexp.MustCompile(`(?m)^\s*(?:public|private|protected|internal|static|sealed|abstract|partial|readonly|unsafe|new|\s)*\b(class|interface|struct|record|enum)\s+([A-Za-z_][A-Za-z0-9_]*)`)
	csMethodRe = regexp.MustCompile(`(?m)^\s*(?:\[[^\]]+\]\s*)*(?:public|private|protected|internal|static|virtual|override|abstract|async|sealed|new|extern|unsafe|partial|\s)+[A-Za-z_][A-Za-z0-9_<>,\.\[\]\?\s]*\s+([A-Za-z_][A-Za-z0-9_]*)\s*\([^;{}]*\)\s*(?:\{|=>)`)
	goTypeRe   = regexp.MustCompile(`(?m)^\s*type\s+([A-Za-z_][A-Za-z0-9_]*)\s+(struct|interface)\b`)
	goFuncRe   = regexp.MustCompile(`(?m)^\s*func\s+(?:\([^\)]*\)\s*)?([A-Za-z_][A-Za-z0-9_]*)\s*\(`)
	pyRe       = regexp.MustCompile(`(?m)^\s*(class|def|async\s+def)\s+([A-Za-z_][A-Za-z0-9_]*)\s*[\(:]`)
	jsRe       = regexp.MustCompile(`(?m)^\s*(?:export\s+)?(?:async\s+)?(?:function|class)\s+([A-Za-z_$][A-Za-z0-9_$]*)`)
)

func lineAt(text string, offset int) int {
	if offset <= 0 {
		return 1
	}
	return 1 + strings.Count(text[:offset], "\n")
}

func extractSymbols(path, text string) []CodeSymbol {
	ext := strings.ToLower(filepath.Ext(path))
	var out []CodeSymbol
	add := func(name, kind string, pos int) {
		out = append(out, CodeSymbol{Name: name, Kind: kind, Line: lineAt(text, pos)})
	}
	switch ext {
	case ".cs":
		for _, m := range csTypeRe.FindAllStringSubmatchIndex(text, -1) {
			add(text[m[4]:m[5]], text[m[2]:m[3]], m[0])
		}
		for _, m := range csMethodRe.FindAllStringSubmatchIndex(text, -1) {
			add(text[m[2]:m[3]], "method", m[0])
		}
	case ".go":
		for _, m := range goTypeRe.FindAllStringSubmatchIndex(text, -1) {
			add(text[m[2]:m[3]], text[m[4]:m[5]], m[0])
		}
		for _, m := range goFuncRe.FindAllStringSubmatchIndex(text, -1) {
			add(text[m[2]:m[3]], "func", m[0])
		}
	case ".py":
		for _, m := range pyRe.FindAllStringSubmatchIndex(text, -1) {
			add(text[m[4]:m[5]], strings.ReplaceAll(text[m[2]:m[3]], " ", "_"), m[0])
		}
	case ".js", ".ts", ".tsx", ".jsx":
		for _, m := range jsRe.FindAllStringSubmatchIndex(text, -1) {
			add(text[m[2]:m[3]], "symbol", m[0])
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Line < out[j].Line })
	return out
}

func (e *WorkspaceEngine) IndexStats(rootName string) map[string]any {
	e.mu.RLock()
	idx := e.indexes[strings.ToLower(rootName)]
	e.mu.RUnlock()
	if idx == nil {
		return map[string]any{"indexed": false}
	}
	return map[string]any{
		"indexed": true, "root": idx.RootName, "file_count": idx.FileCount,
		"indexed_text_bytes": idx.IndexedText, "built_at": idx.BuiltAt, "dirty": idx.Dirty.Load(),
	}
}

func randomID(prefix string) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d", prefix, time.Now().UnixNano(), os.Getpid())))
	return prefix + hex.EncodeToString(h[:8])
}
