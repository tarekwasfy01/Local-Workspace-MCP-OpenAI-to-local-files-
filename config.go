package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Permissions struct {
	Read        bool `json:"read"`
	Write       bool `json:"write"`
	CopyMove    bool `json:"copy_move"`
	Delete      bool `json:"delete"`
	RunCommands bool `json:"run_commands"`
}

type RootConfig struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Mode      string `json:"mode"` // readonly | readwrite
	Canonical string `json:"-"`
}

type TunnelConfig struct {
	TunnelID               string `json:"tunnel_id"`
	RuntimeAPIKeyProtected string `json:"runtime_api_key_protected"`
	ProfileName            string `json:"profile_name"`
}

type TurboConfig struct {
	Enabled            bool  `json:"enabled"`
	MaxIndexFileBytes  int64 `json:"max_index_file_bytes"`
	MaxIndexTotalBytes int64 `json:"max_index_total_bytes"`
	MaxBatchOperations int   `json:"max_batch_operations"`
	MaxParallelism     int   `json:"max_parallelism"`
}

type AgentConfig struct {
	EnableAPIAgents      bool   `json:"enable_api_agents"`
	WorkerBackend        string `json:"worker_backend"` // hybrid | api | webview
	APIKeyProtected      string `json:"api_key_protected"`
	Model                string `json:"model"`
	MaxAgents            int    `json:"max_agents"`
	MaxOutputTokens      int    `json:"max_output_tokens"`
	MaxTotalOutputTokens int    `json:"max_total_output_tokens"`
}

type Config struct {
	Listen                string       `json:"listen"`
	MCPPath               string       `json:"mcp_path"`
	MaxReadBytes          int64        `json:"max_read_bytes"`
	MaxWriteBytes         int64        `json:"max_write_bytes"`
	BackupBeforeOverwrite bool         `json:"backup_before_overwrite"`
	AuditLog              string       `json:"audit_log"`
	Permissions           Permissions  `json:"permissions"`
	Roots                 []RootConfig `json:"roots"`
	Tunnel                TunnelConfig `json:"tunnel"`
	Turbo                 TurboConfig  `json:"turbo"`
	Agents                AgentConfig  `json:"agents"`
}

func DefaultConfig() *Config {
	return &Config{
		Listen:                "127.0.0.1:8765",
		MCPPath:               "/mcp",
		MaxReadBytes:          1 << 20,
		MaxWriteBytes:         4 << 20,
		BackupBeforeOverwrite: true,
		AuditLog:              "logs/audit.log",
		Permissions:           Permissions{Read: true, Write: true, CopyMove: true, Delete: false, RunCommands: false},
		Roots:                 []RootConfig{},
		Tunnel:                TunnelConfig{ProfileName: "local-workspace-mcp"},
		Turbo:                 TurboConfig{Enabled: true, MaxIndexFileBytes: 2 << 20, MaxIndexTotalBytes: 256 << 20, MaxBatchOperations: 32, MaxParallelism: 12},
		Agents:                AgentConfig{EnableAPIAgents: false, WorkerBackend: "webview", Model: "gpt-5.6-luna", MaxAgents: 2, MaxOutputTokens: 4000, MaxTotalOutputTokens: 8000},
	}
}

func LoadOrCreateConfig(path string) (*Config, error) {
	cfg, err := LoadConfig(path)
	if err == nil {
		return cfg, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	cfg = DefaultConfig()
	if cfg.AuditLog != "" && !filepath.IsAbs(cfg.AuditLog) {
		cfg.AuditLog = filepath.Join(filepath.Dir(path), cfg.AuditLog)
	}
	if err := SaveConfig(path, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func LoadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	// Accept UTF-8 BOM for compatibility with older PowerShell/config editors.
	b = bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
	var cfg Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, err
	}
	applyConfigDefaults(&cfg)
	if cfg.AuditLog != "" && !filepath.IsAbs(cfg.AuditLog) {
		cfg.AuditLog = filepath.Join(filepath.Dir(path), cfg.AuditLog)
	}
	return &cfg, nil
}

func SaveConfig(path string, cfg *Config) error {
	if cfg == nil {
		return fmt.Errorf("nil configuration")
	}
	cp := cloneConfigPortable(cfg)
	for i := range cp.Roots {
		cp.Roots[i].Canonical = ""
	}
	b, err := json.MarshalIndent(cp, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n') // UTF-8 without BOM.
	dir := filepath.Dir(path)
	if dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(path)
		if err2 := os.Rename(tmp, path); err2 != nil {
			_ = os.Remove(tmp)
			return err2
		}
	}
	return nil
}

func cloneConfigPortable(c *Config) *Config {
	cp := *c
	cp.Roots = append([]RootConfig(nil), c.Roots...)
	return &cp
}

func applyConfigDefaults(cfg *Config) {
	backend := strings.ToLower(strings.TrimSpace(cfg.Agents.WorkerBackend))
	if backend != "api" && backend != "webview" && backend != "hybrid" {
		backend = "webview"
	}
	cfg.Agents.WorkerBackend = backend
	if cfg.Turbo.MaxIndexFileBytes <= 0 {
		cfg.Turbo.MaxIndexFileBytes = 2 << 20
	}
	if cfg.Turbo.MaxIndexTotalBytes <= 0 {
		cfg.Turbo.MaxIndexTotalBytes = 256 << 20
	}
	if cfg.Turbo.MaxBatchOperations <= 0 {
		cfg.Turbo.MaxBatchOperations = 32
	}
	if cfg.Turbo.MaxParallelism <= 0 {
		cfg.Turbo.MaxParallelism = 12
	}
	if cfg.Agents.Model == "" {
		cfg.Agents.Model = "gpt-5.6-luna"
	}
	if cfg.Agents.MaxAgents <= 0 {
		cfg.Agents.MaxAgents = 2
	}
	if cfg.Agents.MaxOutputTokens <= 0 {
		cfg.Agents.MaxOutputTokens = 4000
	}
	if cfg.Agents.MaxTotalOutputTokens <= 0 {
		cfg.Agents.MaxTotalOutputTokens = cfg.Agents.MaxAgents * cfg.Agents.MaxOutputTokens
	}
	if cfg.Tunnel.ProfileName == "" {
		cfg.Tunnel.ProfileName = "local-workspace-mcp"
	}
	if cfg.Listen == "" {
		cfg.Listen = "127.0.0.1:8765"
	}
	if cfg.MCPPath == "" {
		cfg.MCPPath = "/mcp"
	}
	if !strings.HasPrefix(cfg.MCPPath, "/") {
		cfg.MCPPath = "/" + cfg.MCPPath
	}
	if cfg.MaxReadBytes <= 0 {
		cfg.MaxReadBytes = 1 << 20
	}
	if cfg.MaxWriteBytes <= 0 {
		cfg.MaxWriteBytes = 4 << 20
	}
}

func (c *Config) Prepare() error {
	applyConfigDefaults(c)
	seen := map[string]bool{}
	for i := range c.Roots {
		r := &c.Roots[i]
		r.Name = strings.TrimSpace(r.Name)
		r.Path = strings.TrimSpace(r.Path)
		r.Mode = strings.ToLower(strings.TrimSpace(r.Mode))
		if r.Name == "" || r.Path == "" {
			return fmt.Errorf("root %d requires non-empty name and path", i)
		}
		key := strings.ToLower(r.Name)
		if seen[key] {
			return fmt.Errorf("duplicate root name %q", r.Name)
		}
		seen[key] = true
		if r.Mode == "" {
			r.Mode = "readonly"
		}
		if r.Mode != "readonly" && r.Mode != "readwrite" {
			return fmt.Errorf("root %q has invalid mode %q", r.Name, r.Mode)
		}
		abs, err := filepath.Abs(r.Path)
		if err != nil {
			return fmt.Errorf("root %q: %w", r.Name, err)
		}
		info, err := os.Stat(abs)
		if err != nil {
			return fmt.Errorf("root %q is not accessible: %w", r.Name, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("root %q is not a directory", r.Name)
		}
		resolved, err := canonicalizeExistingPath(abs)
		if err != nil {
			return fmt.Errorf("root %q canonicalization failed: %w", r.Name, err)
		}
		r.Canonical = filepath.Clean(resolved)
	}
	if c.AuditLog != "" {
		c.AuditLog = filepath.Clean(c.AuditLog)
	}
	return nil
}

func (c *Config) FindRoot(name string) (*RootConfig, error) {
	for i := range c.Roots {
		if strings.EqualFold(c.Roots[i].Name, name) {
			return &c.Roots[i], nil
		}
	}
	return nil, fmt.Errorf("unknown root %q; call list_allowed_roots first", name)
}
