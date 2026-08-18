package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func pathWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func safeRelativePath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" || p == "." {
		return ".", nil
	}
	if filepath.IsAbs(p) {
		return "", fmt.Errorf("absolute paths are not accepted; use root + relative path")
	}
	clean := filepath.Clean(p)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path traversal is not allowed")
	}
	if vol := filepath.VolumeName(clean); vol != "" {
		return "", fmt.Errorf("volume-qualified paths are not allowed")
	}
	return clean, nil
}

// resolvePath verifies lexical containment and resolves the longest existing
// prefix through symlinks/junctions before accepting the target.
func resolvePath(root *RootConfig, relative string, mustExist bool) (string, error) {
	rel, err := safeRelativePath(relative)
	if err != nil {
		return "", err
	}
	candidate := filepath.Clean(filepath.Join(root.Canonical, rel))
	if !pathWithin(root.Canonical, candidate) {
		return "", fmt.Errorf("path escapes allowed root")
	}

	// Resolve the longest existing prefix. This prevents a symlink/junction
	// inside the root from redirecting access outside the allowed root.
	probe := candidate
	var suffix []string
	for {
		_, statErr := os.Lstat(probe)
		if statErr == nil {
			break
		}
		if !os.IsNotExist(statErr) {
			return "", statErr
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return "", fmt.Errorf("could not locate an existing parent")
		}
		suffix = append([]string{filepath.Base(probe)}, suffix...)
		probe = parent
	}

	resolvedPrefix, err := filepath.EvalSymlinks(probe)
	if err != nil {
		return "", fmt.Errorf("symlink/junction resolution failed: %w", err)
	}
	resolvedPrefix, err = filepath.Abs(resolvedPrefix)
	if err != nil {
		return "", err
	}
	if !pathWithin(root.Canonical, filepath.Clean(resolvedPrefix)) {
		return "", fmt.Errorf("path resolves outside allowed root")
	}

	resolved := filepath.Clean(resolvedPrefix)
	for _, part := range suffix {
		resolved = filepath.Join(resolved, part)
	}
	if !pathWithin(root.Canonical, resolved) {
		return "", fmt.Errorf("resolved path escapes allowed root")
	}

	if mustExist {
		if _, err := os.Stat(resolved); err != nil {
			return "", err
		}
		finalResolved, err := filepath.EvalSymlinks(resolved)
		if err != nil {
			return "", err
		}
		finalResolved, _ = filepath.Abs(finalResolved)
		if !pathWithin(root.Canonical, filepath.Clean(finalResolved)) {
			return "", fmt.Errorf("path resolves outside allowed root")
		}
		resolved = filepath.Clean(finalResolved)
	}
	return resolved, nil
}

func requireWritable(cfg *Config, root *RootConfig) error {
	if !cfg.Permissions.Write {
		return fmt.Errorf("global write permission is disabled")
	}
	if root.Mode != "readwrite" {
		return fmt.Errorf("root %q is read-only", root.Name)
	}
	return nil
}
