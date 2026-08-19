package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var agentBusMu sync.Mutex

type AgentTaskSpec struct {
	Title        string `json:"title"`
	Instructions string `json:"instructions"`
}

type AgentTaskState struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Status      string    `json:"status"` // pending|working|complete|failed
	ClaimedBy   string    `json:"claimed_by,omitempty"`
	ClaimedAt   time.Time `json:"claimed_at,omitempty"`
	HeartbeatAt time.Time `json:"heartbeat_at,omitempty"`
	CompletedAt time.Time `json:"completed_at,omitempty"`
	Summary     string    `json:"summary,omitempty"`
	Files       []string  `json:"files,omitempty"`
	Error       string    `json:"error,omitempty"`
}

type AgentJobManifest struct {
	ID             string           `json:"id"`
	Title          string           `json:"title"`
	ProjectPath    string           `json:"project_path"`
	CreatedAt      time.Time        `json:"created_at"`
	UpdatedAt      time.Time        `json:"updated_at"`
	ExpectedWorker int              `json:"expected_workers"`
	Tasks          []AgentTaskState `json:"tasks"`
}

func agentJobBase(root *RootConfig) string {
	return filepath.Join(root.Canonical, ".mcp-agents", "jobs")
}
func agentJobDir(root *RootConfig, jobID string) (string, error) {
	if !strings.HasPrefix(jobID, "job_") || strings.ContainsAny(jobID, `/\\`) {
		return "", fmt.Errorf("invalid job_id")
	}
	return filepath.Join(agentJobBase(root), jobID), nil
}

func writeJSONAtomic(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0644); err != nil {
		return err
	}
	_ = os.Remove(path)
	return os.Rename(tmp, path)
}

func readJobManifest(root *RootConfig, jobID string) (*AgentJobManifest, string, error) {
	dir, err := agentJobDir(root, jobID)
	if err != nil {
		return nil, "", err
	}
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, dir, err
	}
	var m AgentJobManifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, dir, err
	}
	return &m, dir, nil
}

func createAgentJob(root *RootConfig, title, projectPath, sharedContext string, specs []AgentTaskSpec, expected int) (map[string]any, error) {
	if len(specs) == 0 {
		return nil, fmt.Errorf("at least one task is required")
	}
	if expected <= 0 {
		expected = len(specs)
	}
	if expected > 32 {
		expected = 32
	}
	agentBusMu.Lock()
	defer agentBusMu.Unlock()
	id := randomID("job_")
	dir, _ := agentJobDir(root, id)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	m := AgentJobManifest{ID: id, Title: title, ProjectPath: projectPath, CreatedAt: time.Now(), UpdatedAt: time.Now(), ExpectedWorker: expected}
	for i, spec := range specs {
		tid := fmt.Sprintf("task-%03d", i+1)
		m.Tasks = append(m.Tasks, AgentTaskState{ID: tid, Title: spec.Title, Status: "pending"})
		body := fmt.Sprintf("# %s\n\nJob: `%s`\nTask: `%s`\n\n%s\n\n## Result protocol\n\nWhen finished, call `agent_task_submit` for this job/task. Do not edit another worker's result file.\n", spec.Title, id, tid, spec.Instructions)
		if err := os.WriteFile(filepath.Join(dir, tid+"-task.txt"), []byte(body), 0644); err != nil {
			return nil, err
		}
	}
	if strings.TrimSpace(sharedContext) != "" {
		_ = os.WriteFile(filepath.Join(dir, "shared-context.txt"), []byte(sharedContext), 0644)
	}
	workerText := fmt.Sprintf("Use @LocalMCPServer. Call agent_task_claim with root=%q and job_id=%q, read the returned task and any shared context, do the assigned work, then call agent_task_submit with your result.\n", root.Name, id)
	_ = os.WriteFile(filepath.Join(dir, "WORKER-INSTRUCTION.txt"), []byte(workerText), 0644)
	if err := writeJSONAtomic(filepath.Join(dir, "manifest.json"), &m); err != nil {
		return nil, err
	}
	return map[string]any{"job_id": id, "job_path": filepath.ToSlash(relDisplay(root, dir)), "tasks": len(specs), "worker_instruction": strings.TrimSpace(workerText)}, nil
}

func claimAgentTask(root *RootConfig, jobID, workerID string, staleAfter time.Duration) (map[string]any, error) {
	agentBusMu.Lock()
	defer agentBusMu.Unlock()
	m, dir, err := readJobManifest(root, jobID)
	if err != nil {
		return nil, err
	}
	if workerID == "" {
		workerID = randomID("worker_")
	}
	now := time.Now()
	// A WebView worker may be preassigned by the orchestrator before its chat
	// opens. If this exact worker already owns a live task, return that task
	// instead of claiming a second pending one. This makes assignments stable
	// and guarantees one distinct task per launched worker.
	if workerID != "" {
		for i := range m.Tasks {
			t := &m.Tasks[i]
			if t.Status == "working" && t.ClaimedBy == workerID {
				t.HeartbeatAt = now
				m.UpdatedAt = now
				if err := writeJSONAtomic(filepath.Join(dir, "manifest.json"), m); err != nil {
					return nil, err
				}
				taskBytes, _ := os.ReadFile(filepath.Join(dir, t.ID+"-task.txt"))
				contextBytes, _ := os.ReadFile(filepath.Join(dir, "shared-context.txt"))
				return map[string]any{"job_id": jobID, "task_id": t.ID, "worker_id": workerID, "title": t.Title, "task": string(taskBytes), "shared_context": string(contextBytes), "preassigned": true}, nil
			}
		}
	}
	for i := range m.Tasks {
		t := &m.Tasks[i]
		if t.Status == "working" && staleAfter > 0 && !t.HeartbeatAt.IsZero() && now.Sub(t.HeartbeatAt) > staleAfter {
			t.Status = "pending"
			t.ClaimedBy = ""
			t.Error = "released after stale heartbeat"
		}
	}
	for i := range m.Tasks {
		t := &m.Tasks[i]
		if t.Status != "pending" {
			continue
		}
		t.Status = "working"
		t.ClaimedBy = workerID
		t.ClaimedAt = now
		t.HeartbeatAt = now
		m.UpdatedAt = now
		if err := writeJSONAtomic(filepath.Join(dir, "manifest.json"), m); err != nil {
			return nil, err
		}
		taskBytes, _ := os.ReadFile(filepath.Join(dir, t.ID+"-task.txt"))
		contextBytes, _ := os.ReadFile(filepath.Join(dir, "shared-context.txt"))
		return map[string]any{"job_id": jobID, "task_id": t.ID, "worker_id": workerID, "title": t.Title, "task": string(taskBytes), "shared_context": string(contextBytes)}, nil
	}
	return map[string]any{"job_id": jobID, "worker_id": workerID, "status": "no_pending_tasks"}, nil
}

func heartbeatAgentTask(root *RootConfig, jobID, taskID, workerID string) (map[string]any, error) {
	agentBusMu.Lock()
	defer agentBusMu.Unlock()
	m, dir, err := readJobManifest(root, jobID)
	if err != nil {
		return nil, err
	}
	for i := range m.Tasks {
		t := &m.Tasks[i]
		if t.ID != taskID {
			continue
		}
		if t.Status != "working" || (workerID != "" && t.ClaimedBy != workerID) {
			return nil, fmt.Errorf("task is not claimed by this worker")
		}
		t.HeartbeatAt = time.Now()
		m.UpdatedAt = t.HeartbeatAt
		if err := writeJSONAtomic(filepath.Join(dir, "manifest.json"), m); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "task_id": taskID, "heartbeat_at": t.HeartbeatAt}, nil
	}
	return nil, fmt.Errorf("unknown task_id")
}

func submitAgentTask(root *RootConfig, jobID, taskID, workerID, result, summary string, files []string, failed bool, errText string) (map[string]any, error) {
	agentBusMu.Lock()
	defer agentBusMu.Unlock()
	m, dir, err := readJobManifest(root, jobID)
	if err != nil {
		return nil, err
	}
	for i := range m.Tasks {
		t := &m.Tasks[i]
		if t.ID != taskID {
			continue
		}
		if t.Status == "complete" {
			return nil, fmt.Errorf("task is already complete")
		}
		if workerID != "" && t.ClaimedBy != "" && t.ClaimedBy != workerID {
			return nil, fmt.Errorf("task is claimed by another worker")
		}
		now := time.Now()
		t.CompletedAt = now
		t.HeartbeatAt = now
		t.Summary = summary
		t.Files = files
		t.Error = errText
		if failed {
			t.Status = "failed"
		} else {
			t.Status = "complete"
		}
		m.UpdatedAt = now
		resultPath := filepath.Join(dir, t.ID+"-result.txt")
		if err := os.WriteFile(resultPath, []byte(result), 0644); err != nil {
			return nil, err
		}
		if err := writeJSONAtomic(filepath.Join(dir, "manifest.json"), m); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "job_id": jobID, "task_id": taskID, "status": t.Status, "result_path": filepath.ToSlash(relDisplay(root, resultPath))}, nil
	}
	return nil, fmt.Errorf("unknown task_id")
}

func agentJobStatus(root *RootConfig, jobID string) (map[string]any, error) {
	agentBusMu.Lock()
	defer agentBusMu.Unlock()
	m, dir, err := readJobManifest(root, jobID)
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, t := range m.Tasks {
		counts[t.Status]++
	}
	out := map[string]any{"manifest": m, "counts": counts, "job_path": filepath.ToSlash(relDisplay(root, dir))}
	if b, readErr := os.ReadFile(filepath.Join(dir, "api-worker-launch-error.txt")); readErr == nil && len(b) > 0 {
		out["api_worker_launch_error"] = strings.TrimSpace(string(b))
	}
	return out, nil
}

func agentJobResults(root *RootConfig, jobID string, merge bool) (map[string]any, error) {
	agentBusMu.Lock()
	defer agentBusMu.Unlock()
	m, dir, err := readJobManifest(root, jobID)
	if err != nil {
		return nil, err
	}
	results := []map[string]any{}
	var merged strings.Builder
	merged.WriteString("# Agent job results: " + m.Title + "\n\n")
	for _, t := range m.Tasks {
		if t.Status != "complete" && t.Status != "failed" {
			continue
		}
		p := filepath.Join(dir, t.ID+"-result.txt")
		b, _ := os.ReadFile(p)
		item := map[string]any{"task_id": t.ID, "title": t.Title, "status": t.Status, "worker": t.ClaimedBy, "summary": t.Summary, "files": t.Files, "result": string(b)}
		results = append(results, item)
		merged.WriteString("## " + t.ID + " — " + t.Title + "\n\n")
		merged.Write(b)
		merged.WriteString("\n\n")
	}
	out := map[string]any{"job_id": jobID, "results": results, "completed": len(results), "total": len(m.Tasks)}
	if merge {
		p := filepath.Join(dir, "merged.txt")
		_ = os.WriteFile(p, []byte(merged.String()), 0644)
		out["merged_path"] = filepath.ToSlash(relDisplay(root, p))
		out["merged"] = merged.String()
	}
	return out, nil
}

func listAgentJobs(root *RootConfig, limit int) (map[string]any, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	base := agentJobBase(root)
	entries, err := os.ReadDir(base)
	if os.IsNotExist(err) {
		return map[string]any{"jobs": []any{}}, nil
	}
	if err != nil {
		return nil, err
	}
	type row struct {
		ID, Title string
		Updated   time.Time
		Counts    map[string]int
	}
	var rows []row
	for _, d := range entries {
		if !d.IsDir() {
			continue
		}
		m, _, e := readJobManifest(root, d.Name())
		if e != nil {
			continue
		}
		counts := map[string]int{}
		for _, t := range m.Tasks {
			counts[t.Status]++
		}
		rows = append(rows, row{m.ID, m.Title, m.UpdatedAt, counts})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Updated.After(rows[j].Updated) })
	if len(rows) > limit {
		rows = rows[:limit]
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, map[string]any{"job_id": r.ID, "title": r.Title, "updated_at": r.Updated, "counts": r.Counts})
	}
	return map[string]any{"jobs": out}, nil
}
