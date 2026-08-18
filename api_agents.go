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
	if s.Config.Agents.APIKeyProtected == "" {
		return "", fmt.Errorf("OpenAI API key is not configured")
	}
	return unprotectSecret(s.Config.Agents.APIKeyProtected)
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

func (s *Server) toolAPIAgentsRunJob(args map[string]any) (map[string]any, error) {
	if !s.Config.Agents.EnableAPIAgents {
		return nil, fmt.Errorf("API agents are disabled in config")
	}
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	jobID := strArg(args, "job_id")
	agentBusMu.Lock()
	m, dir, err := readJobManifest(r, jobID)
	agentBusMu.Unlock()
	if err != nil {
		return nil, err
	}
	var apiTasks []map[string]any
	var taskIDs []string
	contextBytes, _ := os.ReadFile(filepath.Join(dir, "shared-context.txt"))
	shared := string(contextBytes)
	for _, t := range m.Tasks {
		if t.Status != "pending" {
			continue
		}
		b, _ := os.ReadFile(filepath.Join(dir, t.ID+"-task.txt"))
		prompt := string(b)
		if shared != "" {
			prompt += "\n\n# Shared context\n" + shared
		}
		prompt += "\n\nReturn a concise engineering result in Markdown. Do not claim to have modified files unless the task explicitly asked for it and you were given file tools (you are not)."
		apiTasks = append(apiTasks, map[string]any{"role": t.Title, "prompt": prompt})
		taskIDs = append(taskIDs, t.ID)
	}
	if len(apiTasks) == 0 {
		return map[string]any{"job_id": jobID, "status": "no_pending_tasks"}, nil
	}
	packed := make([]any, len(apiTasks))
	for i, x := range apiTasks {
		packed[i] = x
	}
	res, err := s.toolAPIAgentsParallel(map[string]any{"tasks": packed, "max_agents": float64(intArg(args, "max_agents", s.Config.Agents.MaxAgents)), "model": strArg(args, "model")})
	if err != nil {
		return nil, err
	}
	results, _ := res["results"].([]apiAgentResult)
	submitted := 0
	for i, ar := range results {
		if i >= len(taskIDs) {
			break
		}
		worker := "api-" + ar.ResponseID
		if ar.Error != "" {
			_, _ = submitAgentTask(r, jobID, taskIDs[i], "", ar.Output, "API agent failed", nil, true, ar.Error)
			continue
		}
		_, e := submitAgentTask(r, jobID, taskIDs[i], "", ar.Output, firstLine(ar.Output), nil, false, "")
		if e == nil {
			submitted++
		}
		_ = worker
	}
	res["job_id"] = jobID
	res["submitted_results"] = submitted
	return res, nil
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
