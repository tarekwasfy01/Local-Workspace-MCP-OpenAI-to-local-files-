package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (s *Server) toolAgentJobCreate(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	if err = requireWritable(s.Config, r); err != nil {
		return nil, err
	}
	raw := mapSliceArg(args, "tasks")
	specs := make([]AgentTaskSpec, 0, len(raw))
	for _, x := range raw {
		title := strArg(x, "title")
		ins := strArg(x, "instructions")
		if title == "" || ins == "" {
			return nil, fmt.Errorf("each task requires title and instructions")
		}
		specs = append(specs, AgentTaskSpec{title, ins})
	}
	return createAgentJob(r, strArg(args, "title"), strArg(args, "project_path"), strArg(args, "shared_context"), specs, intArg(args, "expected_workers", len(specs)))
}

func (s *Server) toolAgentWorkerStart(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	if err = requireWritable(s.Config, r); err != nil {
		return nil, err
	}
	stale := time.Duration(intArg(args, "stale_after_seconds", 900)) * time.Second
	workerID := strArg(args, "worker_id")
	requestedJobID := strings.TrimSpace(strArg(args, "job_id"))
	rows := []map[string]any{}
	if requestedJobID != "" {
		rows = append(rows, map[string]any{"job_id": requestedJobID})
	} else {
		jobs, listErr := listAgentJobs(r, 100)
		if listErr != nil {
			return nil, listErr
		}
		rows, _ = jobs["jobs"].([]map[string]any)
	}
	for _, row := range rows {
		jobID, _ := row["job_id"].(string)
		if jobID == "" {
			continue
		}
		claimed, claimErr := claimAgentTask(r, jobID, workerID, stale)
		if claimErr != nil {
			continue
		}
		if status, _ := claimed["status"].(string); status == "no_pending_tasks" {
			continue
		}
		claimed["worker_rules"] = []string{
			"Work on exactly this one claimed task.",
			"Read and follow the complete task text and shared context.",
			"Use the local workspace directly and avoid overwriting another worker's unrelated files.",
			"Run relevant tests when practical.",
			"When finished, call agent_task_submit using the returned job_id, task_id and worker_id.",
			"Never claim a second task in this chat.",
		}
		claimed["startup_mode"] = "automatic_worker"
		return claimed, nil
	}
	return map[string]any{
		"status":  "no_open_tasks",
		"message": "No pending task was found in the recent agent jobs for this root.",
	}, nil
}

func (s *Server) toolAgentTaskClaim(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	if err = requireWritable(s.Config, r); err != nil {
		return nil, err
	}
	return claimAgentTask(r, strArg(args, "job_id"), strArg(args, "worker_id"), time.Duration(intArg(args, "stale_after_seconds", 900))*time.Second)
}
func (s *Server) toolAgentHeartbeat(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	if err = requireWritable(s.Config, r); err != nil {
		return nil, err
	}
	return heartbeatAgentTask(r, strArg(args, "job_id"), strArg(args, "task_id"), strArg(args, "worker_id"))
}
func (s *Server) toolAgentSubmit(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	if err = requireWritable(s.Config, r); err != nil {
		return nil, err
	}
	jobID := strArg(args, "job_id")
	taskID := strArg(args, "task_id")
	workerID := strArg(args, "worker_id")
	out, err := submitAgentTask(r, jobID, taskID, workerID, strArg(args, "result"), strArg(args, "summary"), stringSliceArg(args, "files"), boolArg(args, "failed"), strArg(args, "error"))
	if err == nil {
		workerTaskFinished(workerID, jobID, taskID)
	}
	return out, err
}
func (s *Server) toolAgentJobStatus(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	return agentJobStatus(r, strArg(args, "job_id"))
}
func (s *Server) toolAgentJobResults(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	return agentJobResults(r, strArg(args, "job_id"), boolArg(args, "merge"))
}
func (s *Server) toolAgentJobsList(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	return listAgentJobs(r, intArg(args, "limit", 30))
}

func (s *Server) toolAgentBusBootstrap(args map[string]any) (map[string]any, error) {
	return map[string]any{
		"resource_uri":        agentBusResourceURI,
		"name":                "AGENT-BUS-INSTRUCTIONS.txt",
		"instructions":        agentBusInstructions(),
		"worker_backend":      s.Config.Agents.WorkerBackend,
		"api_workers_enabled": s.Config.Agents.EnableAPIAgents,
		"recommended_main_flow": []string{
			"coding_job_create",
			"agent_workers_launch",
			"agent_workers_status",
			"agent_workers_collect",
			"apply_and_validate",
		},
	}, nil
}

func newestAgentJobID(root *RootConfig, requireOpen bool) (string, error) {
	jobs, err := listAgentJobs(root, 100)
	if err != nil {
		return "", err
	}
	rows, _ := jobs["jobs"].([]map[string]any)
	for _, row := range rows {
		id, _ := row["job_id"].(string)
		if id == "" {
			continue
		}
		if !requireOpen {
			return id, nil
		}
		counts, _ := row["counts"].(map[string]int)
		if counts != nil && (counts["pending"] > 0 || counts["working"] > 0) {
			return id, nil
		}
		// JSON-shaped maps may have been converted through interface{} elsewhere.
		if generic, ok := row["counts"].(map[string]any); ok {
			if intFromAny(generic["pending"]) > 0 || intFromAny(generic["working"]) > 0 {
				return id, nil
			}
		}
	}
	if requireOpen {
		return "", fmt.Errorf("no open agent job was found")
	}
	return "", fmt.Errorf("no agent job was found")
}

func normalizeWorkerBackend(value string) string {
	switch value {
	case "api", "webview", "hybrid":
		return value
	default:
		return "webview"
	}
}

func (s *Server) reserveAgentLaunch(rootName, jobID string, force bool) (bool, time.Duration) {
	if force {
		return true, 0
	}
	key := rootName + "|" + jobID
	now := time.Now()
	s.agentLaunchMu.Lock()
	defer s.agentLaunchMu.Unlock()
	if s.agentLaunchAt == nil {
		s.agentLaunchAt = make(map[string]time.Time)
	}
	if last, ok := s.agentLaunchAt[key]; ok {
		age := now.Sub(last)
		if age < 90*time.Second {
			return false, 90*time.Second - age
		}
	}
	s.agentLaunchAt[key] = now
	return true, 0
}

func (s *Server) toolAgentWorkersLaunch(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	if err = requireWritable(s.Config, r); err != nil {
		return nil, err
	}
	jobID := strArg(args, "job_id")
	if jobID == "" {
		jobID, err = newestAgentJobID(r, true)
		if err != nil {
			return nil, err
		}
	}
	m, _, err := readJobManifest(r, jobID)
	if err != nil {
		return nil, err
	}
	count := intArg(args, "count", m.ExpectedWorker)
	if count < 1 {
		count = 1
	}
	if count > 8 {
		count = 8
	}
	backend := normalizeWorkerBackend(strArg(args, "backend"))
	if strArg(args, "backend") == "" {
		backend = normalizeWorkerBackend(s.Config.Agents.WorkerBackend)
	}
	if ok, retryAfter := s.reserveAgentLaunch(r.Name, jobID, boolArg(args, "force")); !ok {
		return map[string]any{
			"job_id": jobID, "status": "already_launched_recently",
			"retry_after_seconds": int(retryAfter.Seconds()) + 1,
			"note":                "Duplicate worker launch suppressed to prevent request bursts. Use force=true only when a second launch wave is intentional.",
		}, nil
	}

	launchAPI := func(requireEnabled bool) (map[string]any, error) {
		if requireEnabled && !s.Config.Agents.EnableAPIAgents {
			return nil, fmt.Errorf("API workers are disabled for hybrid mode; enable optional API subagents or choose backend=api explicitly")
		}
		if _, keyErr := s.apiKey(); keyErr != nil {
			return nil, keyErr
		}
		model := strArg(args, "model")
		runArgs := map[string]any{
			"root":       r.Name,
			"job_id":     jobID,
			"max_agents": float64(count),
			"model":      model,
		}
		go func() {
			_, runErr := s.runAPIAgentsJob(runArgs, requireEnabled)
			if runErr != nil {
				if dir, dirErr := agentJobDir(r, jobID); dirErr == nil {
					_ = os.WriteFile(filepath.Join(dir, "api-worker-launch-error.txt"), []byte(runErr.Error()+"\n"), 0644)
				}
			}
		}()
		return map[string]any{
			"job_id":           jobID,
			"backend":          "api",
			"workers_launched": count,
			"login_required":   false,
			"status":           "started",
			"result_transport": "MCP Agent Bus files",
			"poll_with":        "agent_workers_status",
		}, nil
	}

	launchWebView := func() (map[string]any, error) {
		// Reserve a different task for every WebView before any chat opens. The
		// worker-specific ID is then passed into agent_worker_start; claimAgentTask
		// returns that same reservation instead of allowing a second claim.
		launches := make([]WorkerViewLaunch, 0, count)
		assignments := make([]map[string]any, 0, count)
		for i := 0; i < count; i++ {
			workerID := randomID("webview_worker_")
			claimed, claimErr := claimAgentTask(r, jobID, workerID, 15*time.Minute)
			if claimErr != nil {
				return nil, claimErr
			}
			if status, _ := claimed["status"].(string); status == "no_pending_tasks" {
				break
			}
			taskID := strArg(claimed, "task_id")
			title := strArg(claimed, "title")
			instruction := fmt.Sprintf(`@LocalMCPServer

AUTO WORKER START

Use the connected LocalMCPServer now. Call agent_worker_start with root=%q, job_id=%q and worker_id=%q. This worker has already been reserved exactly task_id=%q (%s). Work on exactly the single task returned. If agent_worker_start returns a different task_id, stop and report the mismatch instead of working on it. Use the local workspace directly, run relevant tests when practical, and finish with agent_task_submit using the returned job_id, task_id and worker_id. Never claim a second task. Do not merely describe the procedure; execute it.`, r.Name, jobID, workerID, taskID, title)
			launches = append(launches, WorkerViewLaunch{WorkerID: workerID, JobID: jobID, TaskID: taskID, Title: title, Instruction: instruction})
			assignments = append(assignments, map[string]any{"worker_id": workerID, "task_id": taskID, "title": title})
		}
		if len(launches) == 0 {
			return map[string]any{
				"job_id": jobID, "backend": "webview", "workers_launched": 0,
				"status": "no_pending_tasks", "assignments": assignments,
			}, nil
		}
		if err := launchEmbeddedWorkerWebViews(launches); err != nil {
			return nil, err
		}
		return map[string]any{
			"job_id":             jobID,
			"backend":            "webview",
			"workers_launched":   len(launches),
			"tasks_preassigned":  true,
			"assignments":        assignments,
			"login_required":     "only if the persistent ChatGPT WebView2 profile is not already signed in; use the GUI ChatGPT Login button once",
			"result_transport":   "MCP Agent Bus files",
			"bootstrap_resource": agentBusResourceURI,
		}, nil
	}

	switch backend {
	case "api":
		return launchAPI(false)
	case "webview":
		return launchWebView()
	default: // hybrid
		if s.Config.Agents.EnableAPIAgents {
			if result, apiErr := launchAPI(true); apiErr == nil {
				result["requested_backend"] = "hybrid"
				return result, nil
			}
		}
		result, webErr := launchWebView()
		if webErr != nil {
			return nil, webErr
		}
		result["requested_backend"] = "hybrid"
		result["note"] = "Hybrid used WebView because API workers were disabled, missing a usable key, or API launch failed."
		return result, nil
	}
}

func (s *Server) toolCodingParallelStart(args map[string]any) (map[string]any, error) {
	// One high-level main-chat call: create a coding job and immediately launch
	// its workers. This minimizes MCP round-trips and makes automatic worker use
	// reliable even when the user never mentions agents explicitly.
	workers := intArg(args, "workers", 2)
	if workers < 2 {
		workers = 2
	}
	if workers > 8 {
		workers = 8
	}
	createArgs := map[string]any{
		"root": strArg(args, "root"), "goal": strArg(args, "goal"),
		"title": strArg(args, "title"), "project_path": strArg(args, "project_path"),
		"workers": float64(workers),
	}
	created, err := s.toolCodingJobCreate(createArgs)
	if err != nil {
		return nil, err
	}
	jobID, _ := created["job_id"].(string)
	launchArgs := map[string]any{
		"root": strArg(args, "root"), "job_id": jobID, "count": float64(workers),
		"backend": strArg(args, "backend"), "model": strArg(args, "model"),
	}
	launched, err := s.toolAgentWorkersLaunch(launchArgs)
	if err != nil {
		created["worker_launch_error"] = err.Error()
		created["status"] = "job_created_worker_launch_failed"
		return created, nil
	}
	return map[string]any{
		"status": "parallel_coding_started", "job_id": jobID,
		"job": created, "worker_launch": launched,
		"main_chat_role":          "monitor_and_validator_only",
		"main_chat_must_not_edit": true,
		"next_step":               "Workers own all implementation and integration. Main must only monitor with agent_workers_status, collect after completion, and validate with read/search/git/build/test tools. Main must never patch, integrate or implement user-requested code. If validation finds a defect, conflict, integration issue or missing work, launch a new coding_parallel_start fix job instead of editing it directly.",
	}, nil
}

func (s *Server) toolAgentWorkersStatus(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	jobID := strArg(args, "job_id")
	if jobID == "" {
		jobID, err = newestAgentJobID(r, false)
		if err != nil {
			return nil, err
		}
	}
	out, err := agentJobStatus(r, jobID)
	if err == nil {
		out["job_id"] = jobID
		out["backend"] = normalizeWorkerBackend(s.Config.Agents.WorkerBackend)
		pending, working := 0, 0
		if counts, ok := out["counts"].(map[string]int); ok {
			pending, working = counts["pending"], counts["working"]
		}
		if pending > 0 || working > 0 {
			out["main_chat_role"] = "monitor_only"
			out["main_chat_action"] = "Workers are active. Main must not edit implementation files or duplicate their work. Only monitor status. Collect after pending=0 and working=0."
		} else {
			out["main_chat_role"] = "validator_only"
			out["main_chat_action"] = "Workers finished. Collect results and validate the actual workspace with read/search/git/build/test tools. Do not integrate or patch anything yourself; delegate every correction or integration issue through a new coding_parallel_start job."
		}
	}
	return out, err
}

func (s *Server) toolAgentWorkersCollect(args map[string]any) (map[string]any, error) {
	r, err := s.getRoot(args, "root")
	if err != nil {
		return nil, err
	}
	jobID := strArg(args, "job_id")
	if jobID == "" {
		jobID, err = newestAgentJobID(r, false)
		if err != nil {
			return nil, err
		}
	}
	status, statusErr := agentJobStatus(r, jobID)
	if statusErr != nil {
		return nil, statusErr
	}
	pending, working := 0, 0
	if counts, ok := status["counts"].(map[string]int); ok {
		pending, working = counts["pending"], counts["working"]
	}
	if pending > 0 || working > 0 {
		return map[string]any{
			"job_id": jobID, "status": "workers_still_active", "counts": status["counts"],
			"main_chat_role": "orchestrator_only",
			"next_step":      "Do not duplicate worker implementation. Collect is intentionally deferred until pending=0 and working=0. Use agent_workers_status later.",
		}, nil
	}
	merge := true
	if v, ok := args["merge"].(bool); ok {
		merge = v
	}
	out, err := agentJobResults(r, jobID, merge)
	if err == nil {
		out["main_chat_role"] = "validation_only"
		out["next_step"] = "Workers wrote the shared workspace. Main chat must only inspect results and run read/search/git/build/test validation. Do not integrate, patch or resolve conflicts directly. If validation exposes any issue, launch a new coding_parallel_start fix/integration job."
	}
	return out, err
}
