//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type ShellSession struct{ ID, Root, WorkDir string }
type ShellSessionManager struct{}

func NewShellSessionManager() *ShellSessionManager { return &ShellSessionManager{} }
func (m *ShellSessionManager) Start(root, workDir string) (*ShellSession, error) {
	return nil, fmt.Errorf("persistent shell is Windows-only")
}
func (m *ShellSessionManager) Exec(id, command string, timeout time.Duration) (string, error) {
	return "", fmt.Errorf("persistent shell is Windows-only")
}
func (m *ShellSessionManager) Stop(id string) error          { return nil }
func (m *ShellSessionManager) CloseAll()                     {}
func protectSecret(s string) (string, error)                 { return s, nil }
func unprotectSecret(s string) (string, error)               { return s, nil }
func (e *WorkspaceEngine) startRootWatcher(root *RootConfig) {}
func appDataDir() string                                     { return filepath.Join(os.TempDir(), "LocalWorkspaceMCP") }
