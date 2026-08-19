//go:build !windows

package main

import "fmt"

func launchEmbeddedWorkerWebViews(specs []WorkerViewLaunch) error {
	return fmt.Errorf("ChatGPT WebView workers are Windows-only")
}

func launchVisibleWorkerWebViewPrompts(instructions []string) error {
	return fmt.Errorf("ChatGPT WebView workers are Windows-only")
}

func launchVisibleWorkerWebViews(count int, instruction string) error {
	return fmt.Errorf("ChatGPT WebView workers are Windows-only")
}

func workerTaskFinished(workerID, jobID, taskID string) {}
