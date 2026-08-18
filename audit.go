package main

import (
	"encoding/json"
	"os"
	"sync"
	"time"
)

var auditMu sync.Mutex

type AuditEntry struct {
	Time   string `json:"time"`
	Remote string `json:"remote"`
	Tool   string `json:"tool"`
	Root   string `json:"root,omitempty"`
	Path   string `json:"path,omitempty"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
}

func audit(cfg *Config, entry AuditEntry) {
	if cfg.AuditLog == "" {
		return
	}
	entry.Time = time.Now().UTC().Format(time.RFC3339Nano)
	b, _ := json.Marshal(entry)
	auditMu.Lock()
	defer auditMu.Unlock()
	f, err := os.OpenFile(cfg.AuditLog, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}
