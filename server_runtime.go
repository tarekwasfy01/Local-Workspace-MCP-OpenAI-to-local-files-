//go:build windows

package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"
)

type ServerRuntime struct {
	mu         sync.Mutex
	httpServer *http.Server
	listener   net.Listener
	running    bool
	engine     *WorkspaceEngine
}

func NewServerRuntime() *ServerRuntime { return &ServerRuntime{engine: NewWorkspaceEngine()} }

func (r *ServerRuntime) IsRunning() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running
}

func (r *ServerRuntime) Start(cfg *Config, logger func(string)) error {
	prepared := cloneConfig(cfg)
	if err := prepared.Prepare(); err != nil {
		return err
	}

	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return nil
	}

	ln, err := net.Listen("tcp", prepared.Listen)
	if err != nil {
		r.mu.Unlock()
		return err
	}

	toolServer := NewServer(prepared)
	toolServer.Engine = r.engine
	mux := http.NewServeMux()
	mux.HandleFunc(prepared.MCPPath, toolServer.HandleMCP)
	mux.HandleFunc("/health", toolServer.HandleHealth)
	mux.HandleFunc("/", toolServer.HandleIndex)

	hs := &http.Server{
		Addr:              prepared.Listen,
		Handler:           securityHeaders(mux),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      0, // long build/test/agent calls may legitimately run for minutes
		IdleTimeout:       5 * time.Minute,
	}
	r.httpServer = hs
	r.listener = ln
	r.running = true
	r.mu.Unlock()

	go func() {
		err := hs.Serve(ln)
		if err != nil && err != http.ErrServerClosed && logger != nil {
			logger("HTTP server error: " + err.Error())
		}
		r.mu.Lock()
		if r.httpServer == hs {
			r.running = false
			r.httpServer = nil
			r.listener = nil
		}
		r.mu.Unlock()
	}()
	return nil
}

func (r *ServerRuntime) Stop(timeout time.Duration) error {
	r.mu.Lock()
	hs := r.httpServer
	if hs == nil || !r.running {
		r.running = false
		r.mu.Unlock()
		return nil
	}
	r.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	err := hs.Shutdown(ctx)
	if err != nil {
		_ = hs.Close()
	}

	r.mu.Lock()
	if r.httpServer == hs {
		r.running = false
		r.httpServer = nil
		r.listener = nil
	}
	r.mu.Unlock()
	return err
}

func (r *ServerRuntime) Restart(cfg *Config, logger func(string)) error {
	if err := r.Stop(5 * time.Second); err != nil && logger != nil {
		logger("Graceful stop warning: " + err.Error())
	}
	// Let Windows release the listening socket before rebinding.
	time.Sleep(50 * time.Millisecond)
	if err := r.Start(cfg, logger); err != nil {
		return fmt.Errorf("restart failed: %w", err)
	}
	return nil
}

func cloneConfig(c *Config) *Config {
	cp := *c
	cp.Roots = append([]RootConfig(nil), c.Roots...)
	return &cp
}
