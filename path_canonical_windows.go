//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var procGetFinalPathNameByHandleW = kernel32.NewProc("GetFinalPathNameByHandleW")

// canonicalizeExistingPath resolves Windows reparse points/junctions by asking
// the kernel for the final path of an opened handle. This is more reliable for
// temporary/test directories than filepath.EvalSymlinks, which can return
// ERROR_ACCESS_DENIED for otherwise accessible directories on some Windows
// configurations.
func canonicalizeExistingPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(abs); err != nil {
		return "", err
	}

	f, err := os.Open(abs)
	if err != nil {
		return "", err
	}
	defer f.Close()

	// 32K comfortably covers normal Win32 extended-length paths. Retry with a
	// larger buffer if Windows reports a required size greater than this.
	size := uint32(32768)
	for attempts := 0; attempts < 2; attempts++ {
		buf := make([]uint16, size)
		r, _, callErr := procGetFinalPathNameByHandleW.Call(
			f.Fd(),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(size),
			0, // FILE_NAME_NORMALIZED | VOLUME_NAME_DOS
		)
		if r == 0 {
			return "", fmt.Errorf("GetFinalPathNameByHandleW: %v", callErr)
		}
		if uint32(r) >= size {
			size = uint32(r) + 1
			continue
		}
		final := syscall.UTF16ToString(buf[:int(r)])
		final = normalizeWindowsFinalPath(final)
		final, err = filepath.Abs(final)
		if err != nil {
			return "", err
		}
		return filepath.Clean(final), nil
	}
	return "", fmt.Errorf("GetFinalPathNameByHandleW returned an unexpectedly long path")
}

func normalizeWindowsFinalPath(path string) string {
	// GetFinalPathNameByHandleW commonly returns extended-length DOS/UNC paths.
	// Convert them back to the ordinary form expected by filepath.Rel and by the
	// rest of the MCP root-containment checks.
	if strings.HasPrefix(path, `\\?\UNC\`) {
		return `\\` + strings.TrimPrefix(path, `\\?\UNC\`)
	}
	if strings.HasPrefix(path, `\\?\`) {
		return strings.TrimPrefix(path, `\\?\`)
	}
	return path
}
