package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type apiAgentUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	TotalTokens  int `json:"total_tokens"`
}

type apiAgentResult struct {
	Index      int           `json:"index"`
	Role       string        `json:"role,omitempty"`
	Output     string        `json:"output,omitempty"`
	Error      string        `json:"error,omitempty"`
	ResponseID string        `json:"response_id,omitempty"`
	Usage      apiAgentUsage `json:"usage"`
	DurationMS int64         `json:"duration_ms"`
}

func (s *Server) apiKey() (string, error) {
	if v := strings.TrimSpace(os.Getenv("OPENAI_API_KEY")); v != "" {
		return v, nil
	}
	if s.Config.Agents.APIKeyProtected != "" {
		if v, err := unprotectSecret(s.Config.Agents.APIKeyProtected); err == nil && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), nil
		}
	}
	// Convenience fallback: users often already entered an OpenAI runtime key
	// for the Secure MCP Tunnel. If that key also has Responses API permission,
	// API workers can reuse it and no second key entry is required. Tunnel-only
	// keys will be rejected cleanly by the Responses API.
	if s.Config.Tunnel.RuntimeAPIKeyProtected != "" {
		if v, err := unprotectSecret(s.Config.Tunnel.RuntimeAPIKeyProtected); err == nil && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), nil
		}
	}
	return "", fmt.Errorf("OpenAI API key is not configured; set OPENAI_API_KEY, the Agent API key, or a tunnel key that also has Responses API permission")
}

func extractResponseText(root map[string]any) string {
	if v, ok := root["output_text"].(string); ok && v != "" {
		return v
	}
	var out strings.Builder
	items, _ := root["output"].([]any)
	for _, iv := range items {
		item, _ := iv.(map[string]any)
		content, _ := item["content"].([]any)
		for _, cv := range content {
			c, _ := cv.(map[string]any)
			if t, ok := c["text"].(string); ok && t != "" {
				if out.Len() > 0 {
					out.WriteString("\n")
				}
				out.WriteString(t)
			}
		}
	}
	return out.String()
}

func callOpenAIResponse(ctx context.Context, key, model, input string, maxTokens int) (apiAgentResult, error) {
	body := map[string]any{"model": model, "input": input, "store": false, "max_output_tokens": maxTokens, "safety_identifier": "local-workspace-mcp"}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.openai.com/v1/responses", bytes.NewReader(b))
	if err != nil {
		return apiAgentResult{}, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 20 * time.Minute}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return apiAgentResult{DurationMS: time.Since(start).Milliseconds()}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return apiAgentResult{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return apiAgentResult{DurationMS: time.Since(start).Milliseconds()}, fmt.Errorf("OpenAI API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return apiAgentResult{}, err
	}
	r := apiAgentResult{DurationMS: time.Since(start).Milliseconds(), Output: extractResponseText(root)}
	r.ResponseID, _ = root["id"].(string)
	if u, ok := root["usage"].(map[string]any); ok {
		r.Usage.InputTokens = intFromAny(u["input_tokens"])
		r.Usage.OutputTokens = intFromAny(u["output_tokens"])
		r.Usage.TotalTokens = intFromAny(u["total_tokens"])
	}
	if r.Output == "" {
		return r, fmt.Errorf("API response contained no text output")
	}
	return r, nil
}

func intFromAny(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case json.Number:
		i, _ := x.Int64()
		return int(i)
	case int:
		return x
	}
	return 0
}

func (s *Server) toolAPIAgentsParallel(args map[string]any) (map[string]any, error) {
	if !s.Config.Agents.EnableAPIAgents {
		return nil, fmt.Errorf("API agents are disabled in config")
	}
	key, err := s.apiKey()
	if err != nil {
		return nil, err
	}
	tasks := mapSliceArg(args, "tasks")
	if len(tasks) == 0 {
		return nil, fmt.Errorf("tasks is required")
	}
	maxAgents := intArg(args, "max_agents", s.Config.Agents.MaxAgents)
	if maxAgents < 1 {
		maxAgents = 1
	}
	if maxAgents > s.Config.Agents.MaxAgents {
		maxAgents = s.Config.Agents.MaxAgents
	}
	if maxAgents > 16 {
		maxAgents = 16
	}
	model := strArg(args, "model")
	if model == "" {
		model = s.Config.Agents.Model
	}
	maxTokens := intArg(args, "max_output_tokens", s.Config.Agents.MaxOutputTokens)
	if maxTokens <= 0 || maxTokens > s.Config.Agents.MaxOutputTokens {
		maxTokens = s.Config.Agents.MaxOutputTokens
	}
	totalBudget := s.Config.Agents.MaxTotalOutputTokens
	if totalBudget <= 0 {
		totalBudget = maxAgents * maxTokens
	}
	out := make([]apiAgentResult, len(tasks))
	sem := make(chan struct{}, maxAgents)
	var wg sync.WaitGroup
	var launched atomic.Int64
	for i, t := range tasks {
		i, t := i, t
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if int(launched.Add(int64(maxTokens))) > totalBudget {
				out[i] = apiAgentResult{Index: i, Error: "token budget exhausted before launch"}
				return
			}
			role := strArg(t, "role")
			prompt := strArg(t, "prompt")
			if role != "" {
				prompt = "Role: " + role + "\n\n" + prompt
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
			defer cancel()
			r, e := callOpenAIResponse(ctx, key, model, prompt, maxTokens)
			r.Index = i
			r.Role = role
			if e != nil {
				r.Error = e.Error()
			}
			out[i] = r
		}()
	}
	wg.Wait()
	usage := apiAgentUsage{}
	for _, r := range out {
		usage.InputTokens += r.Usage.InputTokens
		usage.OutputTokens += r.Usage.OutputTokens
		usage.TotalTokens += r.Usage.TotalTokens
	}
	return map[string]any{"model": model, "results": out, "usage": usage, "note": "API usage is billed separately from ChatGPT subscriptions."}, nil
}

func apiWorkerFunctionTools(allowCommands bool) []map[string]any {
	path := map[string]any{"type": "string", "description": "Path relative to the assigned workspace root."}
	tools := []map[string]any{
		{"type": "function", "name": "workspace_search", "description": "Search indexed workspace source by text/path/symbol relevance.", "parameters": schema(map[string]any{"query": map[string]any{"type": "string"}, "queries": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "extensions": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "max_results": map[string]any{"type": "integer", "minimum": 1, "maximum": 80}}, "query"), "strict": false},
		{"type": "function", "name": "list_directory", "description": "List project files/directories before editing.", "parameters": schema(map[string]any{"path": path, "recursive": map[string]any{"type": "boolean"}, "max_depth": map[string]any{"type": "integer", "minimum": 0, "maximum": 8}}, "path"), "strict": false},
		{"type": "function", "name": "read_file", "description": "Read UTF-8 source text from one workspace file.", "parameters": schema(map[string]any{"path": path, "offset": map[string]any{"type": "integer", "minimum": 0}, "limit_bytes": map[string]any{"type": "integer", "minimum": 1}}, "path"), "strict": false},
		{"type": "function", "name": "write_file", "description": "Create or overwrite a UTF-8 workspace file. Use overwrite=true only intentionally.", "parameters": schema(map[string]any{"path": path, "content": map[string]any{"type": "string"}, "overwrite": map[string]any{"type": "boolean"}}, "path", "content"), "strict": false},
		{"type": "function", "name": "replace_text", "description": "Replace exact text in a workspace file. Prefer this for small targeted edits.", "parameters": schema(map[string]any{"path": path, "old_text": map[string]any{"type": "string"}, "new_text": map[string]any{"type": "string"}, "replace_all": map[string]any{"type": "boolean"}}, "path", "old_text", "new_text"), "strict": false},
		{"type": "function", "name": "build_project", "description": "Build the assigned project and return structured diagnostics.", "parameters": schema(map[string]any{"path": path, "command": map[string]any{"type": "string"}, "timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 1800}}, "path"), "strict": false},
		{"type": "function", "name": "run_tests", "description": "Run project tests and return structured diagnostics.", "parameters": schema(map[string]any{"path": path, "command": map[string]any{"type": "string"}, "timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 1800}}, "path"), "strict": false},
		{"type": "function", "name": "git_status_diff", "description": "Inspect current Git status/diff for the assigned project.", "parameters": schema(map[string]any{"path": path}, "path"), "strict": false},
	}
	if allowCommands {
		tools = append(tools, map[string]any{"type": "function", "name": "run_command", "description": "Run a local command in the assigned workspace. Use only when necessary for the task.", "parameters": schema(map[string]any{"working_directory": path, "command": map[string]any{"type": "string"}, "timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 300}}, "working_directory", "command"), "strict": false})
	}
	return tools
}

func (s *Server) executeAPIWorkerTool(root *RootConfig, name string, args map[string]any) map[string]any {
	args["root"] = root.Name
	var out map[string]any
	var err error
	switch name {
	case "workspace_search":
		out, err = s.toolSmartSearch(args)
	case "list_directory":
		out, err = s.toolListDirectory(args)
	case "read_file":
		args["encoding"] = "text"
		out, err = s.toolRead(args)
	case "write_file":
		out, err = s.toolWrite(args)
	case "replace_text":
		out, err = s.toolReplace(args)
	case "build_project":
		out, err = s.toolBuildProject(args, false)
	case "run_tests":
		out, err = s.toolBuildProject(args, true)
	case "git_status_diff":
		out, err = s.toolGitStatusDiff(args)
	case "run_command":
		if !s.Config.Permissions.RunCommands {
			err = fmt.Errorf("run_command permission is disabled")
		} else {
			out, err = s.toolCommand(args)
		}
	default:
		err = fmt.Errorf("API worker tool %q is not allowed", name)
	}
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	return map[string]any{"ok": true, "result": out}
}

func postResponseJSON(ctx context.Context, key string, body map[string]any) (map[string]any, error) {
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.openai.com/v1/responses", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 20 * time.Minute}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("OpenAI API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, err
	}
	return root, nil
}

func (s *Server) callOpenAIWorkspaceWorker(ctx context.Context, key, model string, root *RootConfig, task, shared string, maxTokens int) (apiAgentResult, error) {
	prompt := task
	if strings.TrimSpace(shared) != "" {
		prompt += "\n\n# Shared context\n" + shared
	}
	prompt += `

You are one isolated coding worker. Work only on the assigned task. Use the provided local workspace functions to inspect and modify files directly. Do not merely propose a patch if the task asks for implementation. Avoid unrelated files and other workers' areas. Run focused tests/builds when practical. End with a concise Markdown result containing Status, changed/created files, implementation, tests, and remaining issues. Do not claim another Agent Bus task.`

	history := []any{map[string]any{"role": "user", "content": []map[string]any{{"type": "input_text", "text": prompt}}}}
	tools := apiWorkerFunctionTools(s.Config.Permissions.RunCommands)
	start := time.Now()
	var usage apiAgentUsage
	var lastID string
	for round := 0; round < 24; round++ {
		body := map[string]any{"model": model, "input": history, "tools": tools, "tool_choice": "auto", "store": false, "max_output_tokens": maxTokens, "safety_identifier": "local-workspace-mcp-worker"}
		resp, err := postResponseJSON(ctx, key, body)
		if err != nil {
			return apiAgentResult{DurationMS: time.Since(start).Milliseconds()}, err
		}
		lastID, _ = resp["id"].(string)
		if u, ok := resp["usage"].(map[string]any); ok {
			usage.InputTokens += intFromAny(u["input_tokens"])
			usage.OutputTokens += intFromAny(u["output_tokens"])
			usage.TotalTokens += intFromAny(u["total_tokens"])
		}
		output, _ := resp["output"].([]any)
		for _, item := range output {
			history = append(history, item)
		}
		functionCalls := 0
		for _, raw := range output {
			item, _ := raw.(map[string]any)
			if item["type"] != "function_call" {
				continue
			}
			functionCalls++
			name, _ := item["name"].(string)
			callID, _ := item["call_id"].(string)
			argText, _ := item["arguments"].(string)
			callArgs := map[string]any{}
			if strings.TrimSpace(argText) != "" {
				if err := json.Unmarshal([]byte(argText), &callArgs); err != nil {
					callArgs = map[string]any{"_parse_error": err.Error()}
				}
			}
			result := s.executeAPIWorkerTool(root, name, callArgs)
			resultJSON, _ := json.Marshal(result)
			history = append(history, map[string]any{"type": "function_call_output", "call_id": callID, "output": string(resultJSON)})
		}
		if functionCalls == 0 {
			text := extractResponseText(resp)
			if strings.TrimSpace(text) == "" {
				return apiAgentResult{ResponseID: lastID, Usage: usage, DurationMS: time.Since(start).Milliseconds()}, fmt.Errorf("API worker produced no final text")
			}
			return apiAgentResult{Output: text, ResponseID: lastID, Usage: usage, DurationMS: time.Since(start).Milliseconds()}, nil
		}
	}
	return apiAgentResult{ResponseID: lastID, Usage: usage, DurationMS: time.Since(start).Milliseconds()}, fmt.Errorf("API worker exceeded tool-call round limit")
}

func (s *Server) toolAPIAgentsRunJob(args map[string]any) (map[string]any, error) {
	return s.runAPIAgentsJob(args, true)
}

func (s *Server) runAPIAgentsJob(args map[string]any, requireEnabled bool) (map[string]any, error) {
	if requireEnabled && !s.Config.Agents.EnableAPIAgents {
		return nil, fmt.Errorf("API agents are disabled in config")
	}
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	if err = requireWritable(s.Config, r); err != nil {
		return nil, err
	}
	key, err := s.apiKey()
	if err != nil {
		return nil, err
	}
	jobID := strArg(args, "job_id")
	if jobID == "" {
		return nil, fmt.Errorf("job_id is required")
	}
	m, dir, err := readJobManifest(r, jobID)
	if err != nil {
		return nil, err
	}
	maxAgents := intArg(args, "max_agents", s.Config.Agents.MaxAgents)
	if maxAgents < 1 {
		maxAgents = 1
	}
	if maxAgents > s.Config.Agents.MaxAgents {
		maxAgents = s.Config.Agents.MaxAgents
	}
	if maxAgents > 16 {
		maxAgents = 16
	}
	model := strings.TrimSpace(strArg(args, "model"))
	if model == "" {
		model = s.Config.Agents.Model
	}
	maxTokens := s.Config.Agents.MaxOutputTokens
	if maxTokens <= 0 {
		maxTokens = 4000
	}
	if budget := s.Config.Agents.MaxTotalOutputTokens; budget > 0 {
		budgetAgents := budget / maxTokens
		if budgetAgents < 1 {
			budgetAgents = 1
		}
		if maxAgents > budgetAgents {
			maxAgents = budgetAgents
		}
	}
	contextBytes, _ := os.ReadFile(filepath.Join(dir, "shared-context.txt"))
	shared := string(contextBytes)

	type claimedTask struct{ ID, Worker, Title, Text string }
	claimed := []claimedTask{}
	for len(claimed) < maxAgents {
		c, claimErr := claimAgentTask(r, jobID, "", 15*time.Minute)
		if claimErr != nil {
			break
		}
		if st, _ := c["status"].(string); st == "no_pending_tasks" {
			break
		}
		claimed = append(claimed, claimedTask{ID: strArg(c, "task_id"), Worker: strArg(c, "worker_id"), Title: strArg(c, "title"), Text: strArg(c, "task")})
	}
	if len(claimed) == 0 {
		return map[string]any{"job_id": jobID, "status": "no_pending_tasks"}, nil
	}

	results := make([]apiAgentResult, len(claimed))
	var wg sync.WaitGroup
	for i, t := range claimed {
		i, t := i, t
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
			defer cancel()
			res, runErr := s.callOpenAIWorkspaceWorker(ctx, key, model, r, t.Text, shared, maxTokens)
			res.Index, res.Role = i, t.Title
			if runErr != nil {
				res.Error = runErr.Error()
				_, _ = submitAgentTask(r, jobID, t.ID, t.Worker, res.Output, "API worker failed", nil, true, runErr.Error())
			} else {
				_, _ = submitAgentTask(r, jobID, t.ID, t.Worker, res.Output, firstLine(res.Output), nil, false, "")
			}
			results[i] = res
		}()
	}
	wg.Wait()
	usage := apiAgentUsage{}
	succeeded := 0
	for _, res := range results {
		usage.InputTokens += res.Usage.InputTokens
		usage.OutputTokens += res.Usage.OutputTokens
		usage.TotalTokens += res.Usage.TotalTokens
		if res.Error == "" {
			succeeded++
		}
	}
	_ = m
	return map[string]any{"job_id": jobID, "model": model, "backend": "api", "claimed_tasks": len(claimed), "completed": succeeded, "results": results, "usage": usage, "note": "API usage is billed separately from ChatGPT subscriptions."}, nil
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(strings.TrimLeft(l, "#*- "))
		if l != "" {
			if len(l) > 240 {
				return l[:240]
			}
			return l
		}
	}
	return "completed"
}
