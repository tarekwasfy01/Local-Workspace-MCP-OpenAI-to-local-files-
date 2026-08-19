package main

// WorkerViewLaunch describes one preassigned ChatGPT WebView worker. The
// reservation identifiers are known before the UI is created, so each view can
// be closed precisely when its own task is submitted.
type WorkerViewLaunch struct {
	WorkerID    string
	JobID       string
	TaskID      string
	Title       string
	Instruction string
}
