package main

import (
	"fmt"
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
	return submitAgentTask(r, strArg(args, "job_id"), strArg(args, "task_id"), strArg(args, "worker_id"), strArg(args, "result"), strArg(args, "summary"), stringSliceArg(args, "files"), boolArg(args, "failed"), strArg(args, "error"))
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
