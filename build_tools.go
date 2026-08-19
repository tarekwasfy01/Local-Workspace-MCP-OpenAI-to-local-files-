package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

type CommandResult struct {
	Command    string       `json:"command"`
	ExitCode   int          `json:"exit_code"`
	DurationMS int64        `json:"duration_ms"`
	Output     string       `json:"output,omitempty"`
	Errors     []BuildError `json:"errors,omitempty"`
	Warnings   []BuildError `json:"warnings,omitempty"`
}

type BuildError struct {
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
	Column  int    `json:"column,omitempty"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
	Raw     string `json:"raw,omitempty"`
}

var (
	msbuildRe = regexp.MustCompile(`(?i)^(.+?)\((\d+),(\d+)\):\s*(error|warning)\s+([A-Z]+\d+):\s*(.*?)(?:\s+\[[^\]]+\])?$`)
	gccRe     = regexp.MustCompile(`^(.+?):(\d+):(\d+):\s*(error|warning):\s*(.*)$`)
	goErrRe   = regexp.MustCompile(`^(.+\.go):(\d+):(\d+):\s*(.*)$`)
)

func parseBuildDiagnostics(output string) (errs, warns []BuildError) {
	sc := bufio.NewScanner(strings.NewReader(output))
	buf := make([]byte, 64<<10)
	sc.Buffer(buf, 2<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if m := msbuildRe.FindStringSubmatch(line); m != nil {
			be := BuildError{File: strings.TrimSpace(m[1]), Line: atoiSafe(m[2]), Column: atoiSafe(m[3]), Code: m[5], Message: strings.TrimSpace(m[6]), Raw: line}
			if strings.EqualFold(m[4], "error") {
				errs = append(errs, be)
			} else {
				warns = append(warns, be)
			}
			continue
		}
		if m := gccRe.FindStringSubmatch(line); m != nil {
			be := BuildError{File: m[1], Line: atoiSafe(m[2]), Column: atoiSafe(m[3]), Message: strings.TrimSpace(m[5]), Raw: line}
			if strings.EqualFold(m[4], "error") {
				errs = append(errs, be)
			} else {
				warns = append(warns, be)
			}
			continue
		}
		if m := goErrRe.FindStringSubmatch(line); m != nil && strings.Contains(strings.ToLower(m[4]), "undefined") {
			errs = append(errs, BuildError{File: m[1], Line: atoiSafe(m[2]), Column: atoiSafe(m[3]), Message: strings.TrimSpace(m[4]), Raw: line})
		}
	}
	return
}

func atoiSafe(s string) int { var n int; fmt.Sscanf(s, "%d", &n); return n }

func runLocalCommand(wd, command string, timeout time.Duration, maxOutput int) CommandResult {
	if maxOutput <= 0 {
		maxOutput = 512 << 10
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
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
	started := time.Now()
	err := cmd.Run()
	dur := time.Since(started)
	out := buf.String()
	if len(out) > maxOutput {
		out = out[len(out)-maxOutput:]
		out = "[earlier output truncated]\n" + out
	}
	exit := 0
	if ctx.Err() == context.DeadlineExceeded {
		exit = -2
		out += "\n[command timed out]"
	} else if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exit = ee.ExitCode()
		} else {
			exit = -1
			out += "\n" + err.Error()
		}
	}
	es, ws := parseBuildDiagnostics(out)
	return CommandResult{Command: command, ExitCode: exit, DurationMS: dur.Milliseconds(), Output: out, Errors: es, Warnings: ws}
}

func detectProjectCommands(wd string) (build, test string, kind string) {
	// Prefer solution-level commands.
	var sln string
	_ = filepath.WalkDir(wd, func(p string, d os.DirEntry, err error) error {
		if err != nil || sln != "" {
			return nil
		}
		if d.IsDir() && p != wd {
			n := strings.ToLower(d.Name())
			if ignoredIndexDirs[n] {
				return filepath.SkipDir
			}
		}
		ext := strings.ToLower(filepath.Ext(p))
		if !d.IsDir() && (ext == ".sln" || ext == ".slnx") {
			sln = p
			return nil
		}
		return nil
	})
	if sln != "" {
		rel, _ := filepath.Rel(wd, sln)
		q := quoteCmd(rel)
		return "dotnet build " + q + " --nologo", "dotnet test " + q + " --nologo --no-restore", "dotnet-solution"
	}
	if _, err := os.Stat(filepath.Join(wd, "go.mod")); err == nil {
		return "go build ./...", "go test ./...", "go"
	}
	entries, _ := filepath.Glob(filepath.Join(wd, "*.csproj"))
	if len(entries) > 0 {
		rel, _ := filepath.Rel(wd, entries[0])
		q := quoteCmd(rel)
		return "dotnet build " + q + " --nologo", "dotnet test " + q + " --nologo --no-restore", "dotnet-project"
	}
	if _, err := os.Stat(filepath.Join(wd, "package.json")); err == nil {
		return "npm run build --if-present", "npm test -- --runInBand", "node"
	}
	if _, err := os.Stat(filepath.Join(wd, "Cargo.toml")); err == nil {
		return "cargo build", "cargo test", "rust"
	}
	if _, err := os.Stat(filepath.Join(wd, "CMakeLists.txt")); err == nil {
		return "cmake --build build --parallel", "ctest --test-dir build --output-on-failure", "cmake"
	}
	return "", "", "unknown"
}

func quoteCmd(s string) string {
	if strings.ContainsAny(s, " \t&()[]{}^") {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return s
}

func gitStatusDiff(wd string, maxBytes int) map[string]any {
	if maxBytes <= 0 {
		maxBytes = 256 << 10
	}
	status := runLocalCommand(wd, "git status --porcelain=v1 -b", 20*time.Second, maxBytes/4)
	diffstat := runLocalCommand(wd, "git diff --stat", 20*time.Second, maxBytes/4)
	diff := runLocalCommand(wd, "git diff --no-ext-diff --unified=3", 30*time.Second, maxBytes)
	return map[string]any{"status": status.Output, "diff_stat": diffstat.Output, "diff": diff.Output, "git_available": status.ExitCode == 0}
}

func runParallelChecks(wd string, commands []string, timeout time.Duration, maxParallel int) []CommandResult {
	if maxParallel <= 0 {
		maxParallel = 4
	}
	if maxParallel > 16 {
		maxParallel = 16
	}
	out := make([]CommandResult, len(commands))
	sem := make(chan struct{}, maxParallel)
	var wg sync.WaitGroup
	for i, c := range commands {
		i, c := i, c
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = runLocalCommand(wd, c, timeout, 256<<10)
		}()
	}
	wg.Wait()
	return out
}

func projectKeyFiles(wd string, limit int) []string {
	if limit <= 0 {
		limit = 80
	}
	priorities := map[string]int{"readme.md": 0, "go.mod": 0, "package.json": 0, "directory.build.props": 0, "nuget.config": 0, "cmakelists.txt": 0, "cargo.toml": 0}
	type item struct {
		p     string
		score int
	}
	var items []item
	_ = filepath.WalkDir(wd, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && p != wd {
			if ignoredIndexDirs[strings.ToLower(d.Name())] {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(wd, p)
		depth := len(strings.Split(rel, string(filepath.Separator)))
		score := 50 + depth
		b := strings.ToLower(filepath.Base(p))
		if v, ok := priorities[b]; ok {
			score = v + depth
		}
		ext := strings.ToLower(filepath.Ext(p))
		if ext == ".sln" || ext == ".slnx" || ext == ".csproj" {
			score = 1 + depth
		}
		if score < 55 {
			items = append(items, item{filepath.ToSlash(rel), score})
		}
		return nil
	})
	sort.Slice(items, func(i, j int) bool {
		if items[i].score == items[j].score {
			return items[i].p < items[j].p
		}
		return items[i].score < items[j].score
	})
	if len(items) > limit {
		items = items[:limit]
	}
	out := make([]string, len(items))
	for i, x := range items {
		out[i] = x.p
	}
	return out
}
