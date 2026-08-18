package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const modernProtocol = "2026-07-28"
const legacyProtocol = "2025-06-18"

type Server struct {
	Config *Config
	Engine *WorkspaceEngine
}

func NewServer(cfg *Config) *Server { return &Server{Config: cfg, Engine: NewWorkspaceEngine()} }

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
		"ok":        true,
		"name":      "local-workspace-mcp",
		"version":   version,
		"roots":     len(s.Config.Roots),
		"turbo":     true,
		"agent_bus": true,
	})
}

func rejectSuspiciousOrigin(r *http.Request) error {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return nil
	}
	low := strings.ToLower(origin)
	if strings.HasPrefix(low, "http://127.0.0.1") || strings.HasPrefix(low, "http://localhost") || strings.HasPrefix(low, "https://127.0.0.1") || strings.HasPrefix(low, "https://localhost") {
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
			writeRPC(w, http.StatusOK, RPCResponse{JSONRPC: "2.0", ID: req.ID, Error: &RPCError{Code: -32022, Message: "Unsupported protocol version", Data: map[string]any{"supported": []string{modernProtocol, legacyProtocol}, "requested": err.Error()}}})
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
	writeRPC(w, http.StatusOK, RPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result})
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
	var env MetaEnvelope
	if len(params) > 0 && json.Unmarshal(params, &env) == nil && env.Meta != nil {
		if v, ok := env.Meta["io.modelcontextprotocol/protocolVersion"].(string); ok && v != "" {
			if requested != "" && requested != v {
				return fmt.Errorf("%s", v)
			}
			requested = v
		}
	}
	if requested == "" {
		return fmt.Errorf("missing")
	}
	if requested != modernProtocol {
		return fmt.Errorf("%s", requested)
	}
	return nil
}

func (s *Server) dispatch(r *http.Request, req RPCRequest, modern bool) (any, *RPCError) {
	switch req.Method {
	case "server/discover":
		return map[string]any{
			"resultType":        "complete",
			"supportedVersions": []string{modernProtocol, legacyProtocol},
			"capabilities":      map[string]any{"tools": map[string]any{}},
			"_meta":             map[string]any{"io.modelcontextprotocol/serverInfo": map[string]any{"name": "local-workspace-mcp", "version": version}},
		}, nil
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		selected := legacyProtocol
		if p.ProtocolVersion == "2025-03-26" || p.ProtocolVersion == "2024-11-05" {
			selected = p.ProtocolVersion
		}
		return map[string]any{
			"protocolVersion": selected,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "local-workspace-mcp", "version": version},
			"instructions":    "Operate only inside configured roots. For coding work prefer project_snapshot, smart_search/project_search_and_read, read_symbol, batch_tools, replace_many/apply_patch_set and apply_and_validate to minimize MCP roundtrips. Use agent_job_* tools for file-based multi-chat collaboration. Deletion and command execution may be disabled by policy.",
		}, nil
	case "ping":
		if modern {
			return map[string]any{"resultType": "complete"}, nil
		}
		return map[string]any{}, nil
	case "tools/list":
		result := map[string]any{"tools": ToolDefinitions(s.Config)}
		if modern {
			result["resultType"] = "complete"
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
