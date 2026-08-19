package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const modernProtocol = "2026-07-28"
const legacyProtocol = "2025-11-25"
const legacyProtocol20250618 = "2025-06-18"

type Server struct {
	Config        *Config
	Engine        *WorkspaceEngine
	bootstrapMu   sync.Mutex
	bootstrapSeen map[string]bool
	agentLaunchMu sync.Mutex
	agentLaunchAt map[string]time.Time
}

func NewServer(cfg *Config) *Server {
	return &Server{
		Config: cfg, Engine: NewWorkspaceEngine(),
		bootstrapSeen: map[string]bool{}, agentLaunchAt: map[string]time.Time{},
	}
}

func (s *Server) attachBootstrapOnce(remote string, out map[string]any) map[string]any {
	if out == nil {
		out = map[string]any{}
	}
	key := strings.TrimSpace(remote)
	if host, _, err := net.SplitHostPort(key); err == nil && host != "" {
		key = host
	}
	if key == "" {
		key = "unknown"
	}
	s.bootstrapMu.Lock()
	if s.bootstrapSeen == nil {
		s.bootstrapSeen = make(map[string]bool)
	}
	first := !s.bootstrapSeen[key]
	if first {
		s.bootstrapSeen[key] = true
	}
	s.bootstrapMu.Unlock()
	if first {
		out["agent_bus_bootstrap"] = agentBusInstructions()
		out["agent_bus_bootstrap_resource"] = agentBusResourceURI
		out["agent_bus_note"] = "For non-trivial coding work with independent concerns, automatically use coding_parallel_start unless the user asks for sequential work. Do not wait for the user to mention workers."
	}
	return out
}

type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type RPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

type MetaEnvelope struct {
	Meta map[string]any `json:"_meta"`
}

func (s *Server) HandleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintf(w, "Local Workspace MCP v%s\nMCP endpoint: %s\nHealth endpoint: /health\n", version, s.Config.MCPPath)
}

func (s *Server) HandleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":         true,
		"name":       "local-workspace-mcp",
		"version":    version,
		"roots":      len(s.Config.Roots),
		"turbo":      true,
		"agent_bus":  true,
		"tool_count": len(ToolDefinitions(s.Config)),
		"protocol":   legacyProtocol,
	})
}

func rejectSuspiciousOrigin(r *http.Request) error {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return nil
	}
	low := strings.ToLower(origin)
	if strings.HasPrefix(low, "http://127.0.0.1") || strings.HasPrefix(low, "http://localhost") || strings.HasPrefix(low, "https://127.0.0.1") || strings.HasPrefix(low, "https://localhost") || low == "https://chatgpt.com" || strings.HasSuffix(low, ".chatgpt.com") || low == "https://openai.com" || strings.HasSuffix(low, ".openai.com") {
		return nil
	}
	return fmt.Errorf("browser Origin is not allowed")
}

func (s *Server) HandleMCP(w http.ResponseWriter, r *http.Request) {
	if err := rejectSuspiciousOrigin(r); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if r.Method == http.MethodGet {
		// This server intentionally uses request-scoped JSON responses and does
		// not expose a standalone SSE subscription stream.
		w.Header().Set("Allow", "POST")
		http.Error(w, "standalone SSE stream not supported", http.StatusMethodNotAllowed)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 64<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "request too large or unreadable", http.StatusBadRequest)
		return
	}
	var req RPCRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeRPC(w, http.StatusBadRequest, RPCResponse{JSONRPC: "2.0", Error: &RPCError{Code: -32700, Message: "Parse error"}})
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		writeRPC(w, http.StatusBadRequest, RPCResponse{JSONRPC: "2.0", ID: req.ID, Error: &RPCError{Code: -32600, Message: "Invalid Request"}})
		return
	}

	modern := requestIsModern(r, req.Params)
	if modern {
		if err := validateModernVersion(r, req.Params); err != nil {
			writeRPC(w, http.StatusOK, RPCResponse{JSONRPC: "2.0", ID: req.ID, Error: &RPCError{Code: -32022, Message: "Unsupported protocol version", Data: map[string]any{"supported": []string{modernProtocol, legacyProtocol, legacyProtocol20250618}, "requested": err.Error()}}})
			return
		}
	}

	// Notifications have no id and get an empty 202 response.
	notification := len(req.ID) == 0
	if notification {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	result, rpcErr := s.dispatch(r, req, modern)
	if rpcErr != nil {
		writeRPC(w, http.StatusOK, RPCResponse{JSONRPC: "2.0", ID: req.ID, Error: rpcErr})
		return
	}
	if modern {
		result = stampModernResponse(result)
	}
	writeRPC(w, http.StatusOK, RPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result})
}

func stampModernResponse(result any) any {
	m, ok := result.(map[string]any)
	if !ok {
		return result
	}
	meta, _ := m["_meta"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
	}
	if _, exists := meta["io.modelcontextprotocol/serverInfo"]; !exists {
		meta["io.modelcontextprotocol/serverInfo"] = map[string]any{"name": "local-workspace-mcp", "version": version}
	}
	m["_meta"] = meta
	return m
}

func requestIsModern(r *http.Request, params json.RawMessage) bool {
	if strings.TrimSpace(r.Header.Get("Mcp-Protocol-Version")) == modernProtocol {
		return true
	}
	if len(params) == 0 {
		return false
	}
	var env MetaEnvelope
	if json.Unmarshal(params, &env) == nil && env.Meta != nil {
		if v, ok := env.Meta["io.modelcontextprotocol/protocolVersion"].(string); ok && v != "" {
			return true
		}
	}
	return false
}

func validateModernVersion(r *http.Request, params json.RawMessage) error {
	requested := strings.TrimSpace(r.Header.Get("Mcp-Protocol-Version"))
	metaVersion := ""
	var env MetaEnvelope
	if len(params) > 0 && json.Unmarshal(params, &env) == nil && env.Meta != nil {
		if v, ok := env.Meta["io.modelcontextprotocol/protocolVersion"].(string); ok {
			metaVersion = strings.TrimSpace(v)
		}
	}
	// MCP 2026-07-28 is stateless and carries the protocol version in the
	// MCP-Protocol-Version HTTP header. Some clients may additionally mirror
	// it in _meta; if present, require consistency but do not require it.
	if requested == "" {
		requested = metaVersion
	}
	if requested == "" {
		return fmt.Errorf("missing")
	}
	if requested != modernProtocol {
		return fmt.Errorf("%s", requested)
	}
	if metaVersion != "" && metaVersion != requested {
		return fmt.Errorf("%s", metaVersion)
	}
	return nil
}

func (s *Server) dispatch(r *http.Request, req RPCRequest, modern bool) (any, *RPCError) {
	switch req.Method {
	case "server/discover":
		return map[string]any{
			"resultType":        "complete",
			"supportedVersions": []string{modernProtocol, legacyProtocol, legacyProtocol20250618},
			"capabilities":      map[string]any{"tools": map[string]any{}, "resources": map[string]any{}},
			"instructions":      agentBusInstructions(),
			"_meta":             map[string]any{"io.modelcontextprotocol/serverInfo": map[string]any{"name": "local-workspace-mcp", "version": version}},
		}, nil
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		selected := legacyProtocol
		switch p.ProtocolVersion {
		case modernProtocol, legacyProtocol, legacyProtocol20250618, "2025-03-26", "2024-11-05":
			selected = p.ProtocolVersion
		}
		return map[string]any{
			"protocolVersion": selected,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}, "resources": map[string]any{"subscribe": false, "listChanged": false}},
			"serverInfo":      map[string]any{"name": "local-workspace-mcp", "version": version},
			"instructions":    agentBusInstructions(),
		}, nil
	case "ping":
		if modern {
			return map[string]any{"resultType": "complete"}, nil
		}
		return map[string]any{}, nil
	case "resources/list":
		return map[string]any{"resources": []map[string]any{agentBusResource()}, "ttlMs": 3600000, "cacheScope": "global"}, nil
	case "resources/read":
		var p struct {
			URI string `json:"uri"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.URI != agentBusResourceURI {
			return nil, &RPCError{Code: -32602, Message: "Unknown resource URI"}
		}
		return map[string]any{"contents": []map[string]any{{"uri": agentBusResourceURI, "mimeType": "text/plain", "text": agentBusInstructions()}}, "ttlMs": 3600000, "cacheScope": "global"}, nil
	case "tools/list":
		result := map[string]any{"tools": ToolDefinitions(s.Config)}
		if modern {
			result["resultType"] = "complete"
			result["ttlMs"] = 300000
			result["cacheScope"] = "global"
		}
		return result, nil
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
			return nil, &RPCError{Code: -32602, Message: "Invalid tools/call parameters"}
		}
		out, err := s.CallTool(r.RemoteAddr, p.Name, p.Arguments)
		if err != nil {
			result := map[string]any{
				"content": []map[string]any{{"type": "text", "text": err.Error()}},
				"isError": true,
			}
			if modern {
				result["resultType"] = "complete"
			}
			return result, nil
		}
		text, _ := json.MarshalIndent(out, "", "  ")
		result := map[string]any{
			"content":           []map[string]any{{"type": "text", "text": string(text)}},
			"structuredContent": out,
			"isError":           false,
		}
		if modern {
			result["resultType"] = "complete"
		}
		return result, nil
	default:
		return nil, &RPCError{Code: -32601, Message: "Method not found"}
	}
}

func writeRPC(w http.ResponseWriter, status int, resp RPCResponse) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(resp)
}
