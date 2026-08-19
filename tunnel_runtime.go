//go:build windows

package main

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

//go:embed embedded/app.ico
var embeddedAppIcon []byte

const tunnelProfileName = "local-workspace-mcp"

var tunnelIDRe = regexp.MustCompile(`tunnel_[0-9a-f]{32}`)

type TunnelRuntime struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	running bool
}

func NewTunnelRuntime() *TunnelRuntime   { return &TunnelRuntime{} }
func (t *TunnelRuntime) IsRunning() bool { t.mu.Lock(); defer t.mu.Unlock(); return t.running }

func appDataDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "LocalWorkspaceMCP")
}

func ensureEmbeddedRuntime() (string, string, error) {
	dir := filepath.Join(appDataDir(), "runtime")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", "", err
	}
	tunnel := filepath.Join(dir, "tunnel-client.exe")
	icon := filepath.Join(dir, "app.ico")
	if len(embeddedTunnelClient) > 0 {
		if b, err := os.ReadFile(tunnel); err != nil || !bytes.Equal(b, embeddedTunnelClient) {
			if err := os.WriteFile(tunnel, embeddedTunnelClient, 0700); err != nil {
				return "", "", err
			}
		}
	} else {
		external, err := findExternalTunnelClient()
		if err != nil {
			return "", "", err
		}
		tunnel = external
	}
	if b, err := os.ReadFile(icon); err != nil || !bytes.Equal(b, embeddedAppIcon) {
		if err := os.WriteFile(icon, embeddedAppIcon, 0600); err != nil {
			return "", "", err
		}
	}
	return tunnel, icon, nil
}

func findExternalTunnelClient() (string, error) {
	candidates := make([]string, 0, 8)
	if configured := strings.TrimSpace(os.Getenv("TUNNEL_CLIENT_PATH")); configured != "" {
		candidates = append(candidates, configured)
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "tunnel-client.exe"))
	}
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(cwd, "tunnel-client.exe"),
			filepath.Join(cwd, "dist", "tunnel-client.exe"))
	}
	if fromPath, err := exec.LookPath("tunnel-client.exe"); err == nil {
		candidates = append(candidates, fromPath)
	}
	seen := map[string]bool{}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		abs, err := filepath.Abs(candidate)
		if err != nil {
			continue
		}
		key := strings.ToLower(filepath.Clean(abs))
		if seen[key] {
			continue
		}
		seen[key] = true
		if info, err := os.Stat(abs); err == nil && !info.IsDir() {
			return abs, nil
		}
	}
	return "", fmt.Errorf("tunnel-client.exe is not embedded in this source build. Set TUNNEL_CLIENT_PATH or place tunnel-client.exe beside the built application")
}

func hiddenCmd(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	hideConsoleWindow(c)
	return c
}

func tunnelEnv(apiKey, tunnelID string) []string {
	env := os.Environ()
	if apiKey != "" {
		env = append(env, "CONTROL_PLANE_API_KEY="+apiKey)
	}
	if tunnelID != "" {
		env = append(env, "CONTROL_PLANE_TUNNEL_ID="+tunnelID)
	}
	return env
}

func runTunnelTool(bin, apiKey, tunnelID string, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := exec.CommandContext(ctx, bin, args...)
	hideConsoleWindow(c)
	c.Env = tunnelEnv(apiKey, tunnelID)
	out, err := c.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return string(out), fmt.Errorf("tunnel-client timeout")
	}
	if err != nil {
		return string(out), fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func (t *TunnelRuntime) Start(cfg *Config, mcpURL string, logger func(string)) error {
	if cfg == nil {
		return fmt.Errorf("nil config")
	}
	tunnelID := strings.TrimSpace(cfg.Tunnel.TunnelID)
	apiKey, err := unprotectSecret(cfg.Tunnel.RuntimeAPIKeyProtected)
	if err != nil {
		return fmt.Errorf("decrypt runtime API key: %w", err)
	}
	if !tunnelIDRe.MatchString(tunnelID) {
		return fmt.Errorf("Tunnel ID missing or invalid. Use Auto Detect or OpenAI Tunnel Settings.")
	}
	if strings.TrimSpace(apiKey) == "" {
		return fmt.Errorf("Runtime API key missing. Use Auto Detect or Runtime API Keys.")
	}
	bin, _, err := ensureEmbeddedRuntime()
	if err != nil {
		return err
	}

	t.mu.Lock()
	if t.running {
		t.mu.Unlock()
		return nil
	}
	t.mu.Unlock()

	// Prefer the current documented profile flow:
	//   tunnel-client init --profile ... --tunnel-id ... --mcp-server-url ...
	//   tunnel-client doctor --profile ... --explain
	//   tunnel-client run --profile ...
	// Keep the older direct-flag path as a compatibility fallback for embedded
	// tunnel-client builds that predate the profile-oriented CLI.
	profile := runtimeTunnelProfile(cfg.Tunnel.ProfileName, tunnelID, mcpURL)
	profileReady := false
	initArgs := []string{"init", "--sample", "sample_mcp_remote_no_auth", "--profile", profile, "--tunnel-id", tunnelID, "--mcp-server-url", mcpURL}
	if out, e := runTunnelTool(bin, apiKey, tunnelID, 20*time.Second, initArgs...); e == nil {
		profileReady = true
		if logger != nil {
			logger("Tunnel profile prepared: " + profile)
		}
	} else {
		lower := strings.ToLower(out + " " + e.Error())
		if strings.Contains(lower, "already") || strings.Contains(lower, "exist") {
			profileReady = true
			if logger != nil {
				logger("Tunnel profile already exists: " + profile)
			}
		} else if logger != nil {
			logger("Profile setup unavailable; using compatibility mode: " + compactLine(out, e.Error()))
		}
	}

	var runArgs []string
	if profileReady {
		doctorArgs := []string{"doctor", "--profile", profile, "--explain"}
		if out, e := runTunnelTool(bin, apiKey, tunnelID, 25*time.Second, doctorArgs...); e != nil {
			profileReady = false
			if logger != nil {
				logger("Tunnel profile doctor warning; falling back to direct mode: " + compactLine(out, e.Error()))
			}
		} else if logger != nil {
			logger("Tunnel doctor: OK (profile " + profile + ")")
		}
	}
	if profileReady {
		runArgs = []string{"run", "--profile", profile}
	} else {
		common := []string{"--control-plane.tunnel-id", tunnelID, "--mcp.server-url", mcpURL}
		doctorArgs := append([]string{"doctor", "--explain"}, common...)
		if out, e := runTunnelTool(bin, apiKey, tunnelID, 25*time.Second, doctorArgs...); e != nil {
			if logger != nil {
				logger("Tunnel doctor warning: " + compactLine(out, e.Error()))
			}
		} else if logger != nil {
			logger("Tunnel doctor: OK (compatibility mode)")
		}
		runArgs = append([]string{"run"}, common...)
	}
	c := hiddenCmd(bin, runArgs...)
	c.Env = tunnelEnv(apiKey, tunnelID)
	stdout, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := c.StderrPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return err
	}
	t.mu.Lock()
	t.cmd = c
	t.running = true
	t.mu.Unlock()
	if logger != nil {
		logger("Secure MCP Tunnel started. Local admin UI: http://127.0.0.1:8080/ui")
	}
	pipeTunnelLogRC(stdout, logger, "TUNNEL")
	pipeTunnelLogRC(stderr, logger, "TUNNEL")
	go func() {
		err := c.Wait()
		t.mu.Lock()
		if t.cmd == c {
			t.cmd = nil
			t.running = false
		}
		t.mu.Unlock()
		if logger != nil {
			if err != nil {
				logger("Tunnel stopped: " + err.Error())
			} else {
				logger("Tunnel stopped.")
			}
		}
	}()
	return nil
}

func runtimeTunnelProfile(base, tunnelID, mcpURL string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = tunnelProfileName
	}
	base = regexp.MustCompile(`[^A-Za-z0-9._-]+`).ReplaceAllString(base, "-")
	suffix := tunnelID
	if len(suffix) > 8 {
		suffix = suffix[len(suffix)-8:]
	}
	port := "http"
	if m := regexp.MustCompile(`:(\d+)(?:/|$)`).FindStringSubmatch(mcpURL); len(m) == 2 {
		port = m[1]
	}
	return fmt.Sprintf("%s-%s-%s", base, suffix, port)
}

func pipeTunnelLogReader(r interface{ Read([]byte) (int, error) }, logger func(string), prefix string) {
	if logger == nil || r == nil {
		return
	}
	go func() {
		s := bufio.NewScanner(r)
		for s.Scan() {
			line := strings.TrimSpace(s.Text())
			if line != "" {
				logger(prefix + ": " + line)
			}
		}
	}()
}

// typed helper because StdoutPipe returns io.ReadCloser without importing an extra public type.
func pipeTunnelLogRC(r interface{ Read([]byte) (int, error) }, logger func(string), prefix string) {
	pipeTunnelLogReader(r, logger, prefix)
}

func (t *TunnelRuntime) Stop(timeout time.Duration) error {
	t.mu.Lock()
	c := t.cmd
	running := t.running
	t.running = false
	t.cmd = nil
	t.mu.Unlock()
	if !running || c == nil || c.Process == nil {
		return nil
	}
	_ = c.Process.Kill()
	return nil
}

func compactLine(parts ...string) string {
	s := strings.Join(parts, " ")
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 500 {
		s = s[:500] + "…"
	}
	return s
}

func DetectTunnelCredentials() (tunnelID, apiKey, source string) {
	if v := strings.TrimSpace(os.Getenv("CONTROL_PLANE_TUNNEL_ID")); tunnelIDRe.MatchString(v) {
		tunnelID = v
		source = "CONTROL_PLANE_TUNNEL_ID"
	}
	if v := strings.TrimSpace(os.Getenv("CONTROL_PLANE_API_KEY")); v != "" {
		apiKey = v
		source = joinSource(source, "CONTROL_PLANE_API_KEY")
	}
	if apiKey == "" {
		if v := strings.TrimSpace(os.Getenv("OPENAI_API_KEY")); v != "" {
			apiKey = v
			source = joinSource(source, "OPENAI_API_KEY")
		}
	}

	bin, _, err := ensureEmbeddedRuntime()
	if err == nil && tunnelID == "" {
		candidates := [][]string{{"profiles", "list", "--json"}, {"profiles", "list"}, {"admin", "tunnels", "list", "--json"}}
		for _, args := range candidates {
			out, e := runTunnelTool(bin, apiKey, tunnelID, 4*time.Second, args...)
			if e != nil {
				continue
			}
			if m := tunnelIDRe.FindString(out); m != "" {
				tunnelID = m
				source = joinSource(source, "tunnel-client profile")
				break
			}
		}
	}
	if tunnelID == "" {
		for _, base := range []string{filepath.Join(os.Getenv("USERPROFILE"), ".config"), filepath.Join(os.Getenv("USERPROFILE"), ".openai"), filepath.Join(os.Getenv("APPDATA"), "OpenAI"), filepath.Join(os.Getenv("LOCALAPPDATA"), "OpenAI")} {
			_ = filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
				if err != nil || tunnelID != "" {
					return nil
				}
				if d.IsDir() {
					return nil
				}
				ext := strings.ToLower(filepath.Ext(path))
				if ext != ".yaml" && ext != ".yml" && ext != ".json" && ext != ".toml" {
					return nil
				}
				st, e := d.Info()
				if e != nil || st.Size() > 2<<20 {
					return nil
				}
				b, e := os.ReadFile(path)
				if e == nil {
					if m := tunnelIDRe.Find(b); len(m) > 0 {
						tunnelID = string(m)
						source = joinSource(source, "local tunnel profile")
					}
				}
				return nil
			})
		}
	}
	return
}

func joinSource(a, b string) string {
	if a == "" {
		return b
	}
	return a + ", " + b
}

func parseTunnelIDJSON(data []byte) string {
	var any interface{}
	if json.Unmarshal(data, &any) != nil {
		return ""
	}
	return tunnelIDRe.FindString(string(data))
}
