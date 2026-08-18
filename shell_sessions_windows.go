//go:build windows

package main

import (
	"bufio"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

type ShellSession struct {
	ID      string
	Root    string
	WorkDir string
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	lines   chan string
	mu      sync.Mutex
	closed  bool
}

type ShellSessionManager struct {
	mu       sync.Mutex
	sessions map[string]*ShellSession
}

func NewShellSessionManager() *ShellSessionManager {
	return &ShellSessionManager{sessions: make(map[string]*ShellSession)}
}

func (m *ShellSessionManager) Start(root, workDir string) (*ShellSession, error) {
	c := exec.Command("cmd.exe", "/D", "/Q", "/K")
	c.Dir = workDir
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	stdout, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := c.StderrPipe()
	if err != nil {
		return nil, err
	}
	stdin, err := c.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := c.Start(); err != nil {
		return nil, err
	}
	s := &ShellSession{ID: randomID("shell_"), Root: root, WorkDir: workDir, cmd: c, stdin: stdin, lines: make(chan string, 1024)}
	pump := func(r io.Reader) {
		sc := bufio.NewScanner(r)
		buf := make([]byte, 64<<10)
		sc.Buffer(buf, 2<<20)
		for sc.Scan() {
			select {
			case s.lines <- sc.Text():
			default:
			}
		}
	}
	go pump(stdout)
	go pump(stderr)
	go func() {
		_ = c.Wait()
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
	}()
	m.mu.Lock()
	m.sessions[s.ID] = s
	m.mu.Unlock()
	return s, nil
}

func (m *ShellSessionManager) Get(id string) (*ShellSession, error) {
	m.mu.Lock()
	s := m.sessions[id]
	m.mu.Unlock()
	if s == nil {
		return nil, fmt.Errorf("unknown shell session %q", id)
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return nil, fmt.Errorf("shell session is closed")
	}
	return s, nil
}

func (m *ShellSessionManager) Exec(id, command string, timeout time.Duration) (string, error) {
	s, err := m.Get(id)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", fmt.Errorf("shell session is closed")
	}
	marker := "__MCP_DONE_" + strings.TrimPrefix(randomID("m_"), "m_") + "__"
	if _, err := io.WriteString(s.stdin, command+"\r\necho "+marker+"\r\n"); err != nil {
		return "", err
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var b strings.Builder
	for {
		select {
		case line := <-s.lines:
			if strings.Contains(line, marker) {
				return strings.TrimSpace(b.String()), nil
			}
			if b.Len() < 512<<10 {
				b.WriteString(line)
				b.WriteByte('\n')
			}
		case <-timer.C:
			return strings.TrimSpace(b.String()), fmt.Errorf("shell command timed out")
		}
	}
}

func (m *ShellSessionManager) Stop(id string) error {
	m.mu.Lock()
	s := m.sessions[id]
	delete(m.sessions, id)
	m.mu.Unlock()
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.stdin != nil {
		_ = s.stdin.Close()
	}
	if s.cmd != nil && s.cmd.Process != nil {
		return s.cmd.Process.Kill()
	}
	return nil
}

func (m *ShellSessionManager) CloseAll() {
	m.mu.Lock()
	ids := make([]string, 0, len(m.sessions))
	for id := range m.sessions {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	for _, id := range ids {
		_ = m.Stop(id)
	}
}
