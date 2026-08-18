//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

const (
	IMAGE_ICON      = 1
	LR_LOADFROMFILE = 0x0010
	LR_DEFAULTSIZE  = 0x0040
	WM_SETICON      = 0x0080
	ICON_SMALL      = 0
	ICON_BIG        = 1
)

var pLoadImageW = user32.NewProc("LoadImageW")

func applyWindowIcon(hwnd uintptr) {
	_, iconPath, err := ensureEmbeddedRuntime()
	if err != nil {
		return
	}
	p, _ := syscall.UTF16PtrFromString(iconPath)
	h, _, _ := pLoadImageW.Call(0, uintptr(unsafe.Pointer(p)), IMAGE_ICON, 0, 0, LR_LOADFROMFILE|LR_DEFAULTSIZE)
	if h != 0 {
		pSendMessageW.Call(hwnd, WM_SETICON, ICON_BIG, h)
		pSendMessageW.Call(hwnd, WM_SETICON, ICON_SMALL, h)
	}
}
