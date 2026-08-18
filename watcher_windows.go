//go:build windows

package main

import (
	"syscall"
	"time"
	"unsafe"
)

var (
	watcherKernel32        = syscall.NewLazyDLL("kernel32.dll")
	pWatcherCreateFileW    = watcherKernel32.NewProc("CreateFileW")
	pReadDirectoryChangesW = watcherKernel32.NewProc("ReadDirectoryChangesW")
	pWatcherCloseHandle    = watcherKernel32.NewProc("CloseHandle")
)

const (
	fileListDirectory       = 0x0001
	fileShareRead           = 0x00000001
	fileShareWrite          = 0x00000002
	fileShareDelete         = 0x00000004
	openExisting            = 3
	fileFlagBackupSemantics = 0x02000000
	notifyChangeFileName    = 0x00000001
	notifyChangeDirName     = 0x00000002
	notifyChangeLastWrite   = 0x00000010
	notifyChangeSize        = 0x00000008
	invalidHandleValue      = ^uintptr(0)
)

func (e *WorkspaceEngine) startRootWatcher(root *RootConfig) {
	key := stringsLower(root.Name)
	e.watchMu.Lock()
	if e.watched[key] {
		e.watchMu.Unlock()
		return
	}
	e.watched[key] = true
	e.watchMu.Unlock()
	go e.watchRootLoop(root.Name, root.Canonical)
}

func stringsLower(s string) string {
	// tiny local helper avoids adding another import to this Windows-only file.
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

func (e *WorkspaceEngine) watchRootLoop(rootName, path string) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	h, _, _ := pWatcherCreateFileW.Call(
		uintptr(unsafe.Pointer(p)), fileListDirectory,
		fileShareRead|fileShareWrite|fileShareDelete, 0, openExisting,
		fileFlagBackupSemantics, 0,
	)
	if h == 0 || h == invalidHandleValue {
		return
	}
	defer pWatcherCloseHandle.Call(h)
	buf := make([]byte, 64<<10)
	for {
		var returned uint32
		r, _, _ := pReadDirectoryChangesW.Call(
			h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 1,
			notifyChangeFileName|notifyChangeDirName|notifyChangeLastWrite|notifyChangeSize,
			uintptr(unsafe.Pointer(&returned)), 0, 0,
		)
		if r == 0 {
			time.Sleep(time.Second)
			continue
		}
		if returned > 0 {
			e.InvalidateRoot(rootName)
		}
	}
}
