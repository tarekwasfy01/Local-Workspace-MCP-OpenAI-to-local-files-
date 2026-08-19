//go:build windows

package main

import (
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	WM_DESTROY = 0x0002
	WM_SIZE    = 0x0005
	WM_COMMAND = 0x0111
	WM_SETFONT = 0x0030
	WM_APP_UI  = 0x8001

	WS_OVERLAPPEDWINDOW = 0x00CF0000
	WS_VISIBLE          = 0x10000000
	WS_CHILD            = 0x40000000
	WS_CLIPSIBLINGS     = 0x04000000
	WS_CLIPCHILDREN     = 0x02000000
	WS_TABSTOP          = 0x00010000
	WS_BORDER           = 0x00800000
	WS_VSCROLL          = 0x00200000
	WS_EX_CLIENTEDGE    = 0x00000200

	BS_PUSHBUTTON   = 0x00000000
	BS_AUTOCHECKBOX = 0x00000003
	BS_GROUPBOX     = 0x00000007

	ES_AUTOHSCROLL = 0x0080
	ES_MULTILINE   = 0x0004
	ES_AUTOVSCROLL = 0x0040
	ES_READONLY    = 0x0800
	ES_PASSWORD    = 0x0020

	LBS_NOTIFY           = 0x0001
	LBS_NOINTEGRALHEIGHT = 0x0100

	SW_SHOW       = 5
	CW_USEDEFAULT = 0x80000000

	COLOR_WINDOW     = 5
	IDC_ARROW        = 32512
	DEFAULT_GUI_FONT = 17

	BM_GETCHECK     = 0x00F0
	BM_SETCHECK     = 0x00F1
	BST_CHECKED     = 1
	LB_ADDSTRING    = 0x0180
	LB_RESETCONTENT = 0x0184
	LB_GETCURSEL    = 0x0188
	EM_SETSEL       = 0x00B1
	EM_REPLACESEL   = 0x00C2

	MB_OK              = 0x00000000
	MB_YESNO           = 0x00000004
	MB_ICONERROR       = 0x00000010
	MB_ICONQUESTION    = 0x00000020
	MB_ICONINFORMATION = 0x00000040
	IDYES              = 6

	BIF_RETURNONLYFSDIRS = 0x0001
	BIF_EDITBOX          = 0x0010
	BIF_NEWDIALOGSTYLE   = 0x0040

	ID_ROOTS           = 1001
	ID_ADD             = 1002
	ID_REMOVE          = 1003
	ID_TOGGLE          = 1004
	ID_OPENCFG         = 1005
	ID_READ            = 1010
	ID_WRITE           = 1011
	ID_COPYMOVE        = 1012
	ID_DELETE          = 1013
	ID_COMMAND         = 1014
	ID_BACKUP          = 1015
	ID_ENDPOINT        = 1020
	ID_STARTSTOP       = 1021
	ID_LOG             = 1030
	ID_TUNNEL_ID       = 1040
	ID_API_KEY         = 1041
	ID_DETECT_TUNNEL   = 1042
	ID_START_TUNNEL    = 1043
	ID_TUNNEL_SETTINGS = 1044
	ID_API_KEYS        = 1045
	ID_CHATGPT_PLUGINS = 1046
	ID_TUNNEL_UI       = 1047
	ID_LICENSES        = 1048
	ID_AGENT_ENABLE    = 1070
	ID_AGENT_API_KEY   = 1071
	ID_AGENT_COUNT     = 1072
	ID_AGENT_MODEL     = 1073
	ID_OPEN_WORKERS    = 1074
	ID_AGENT_BACKEND   = 1077
	ID_CHATGPT_LOGIN   = 1078
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")

	pRegisterClassExW              = user32.NewProc("RegisterClassExW")
	pCreateWindowExW               = user32.NewProc("CreateWindowExW")
	pDefWindowProcW                = user32.NewProc("DefWindowProcW")
	pShowWindow                    = user32.NewProc("ShowWindow")
	pUpdateWindow                  = user32.NewProc("UpdateWindow")
	pGetMessageW                   = user32.NewProc("GetMessageW")
	pTranslateMessage              = user32.NewProc("TranslateMessage")
	pDispatchMessageW              = user32.NewProc("DispatchMessageW")
	pPostQuitMessage               = user32.NewProc("PostQuitMessage")
	pPostMessageW                  = user32.NewProc("PostMessageW")
	pSendMessageW                  = user32.NewProc("SendMessageW")
	pSetWindowTextW                = user32.NewProc("SetWindowTextW")
	pGetWindowTextW                = user32.NewProc("GetWindowTextW")
	pGetWindowTextLengthW          = user32.NewProc("GetWindowTextLengthW")
	pEnableWindow                  = user32.NewProc("EnableWindow")
	pMoveWindow                    = user32.NewProc("MoveWindow")
	pGetClientRect                 = user32.NewProc("GetClientRect")
	pLoadCursorW                   = user32.NewProc("LoadCursorW")
	pMessageBoxW                   = user32.NewProc("MessageBoxW")
	pSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")

	pGetStockObject       = gdi32.NewProc("GetStockObject")
	pGetModuleHandleW     = kernel32.NewProc("GetModuleHandleW")
	pShellExecuteW        = shell32.NewProc("ShellExecuteW")
	pSHBrowseForFolderW   = shell32.NewProc("SHBrowseForFolderW")
	pSHGetPathFromIDListW = shell32.NewProc("SHGetPathFromIDListW")
	pCoTaskMemFree        = ole32.NewProc("CoTaskMemFree")
	pCoInitializeEx       = ole32.NewProc("CoInitializeEx")
	pCoUninitialize       = ole32.NewProc("CoUninitialize")
	pOpenClipboard        = user32.NewProc("OpenClipboard")
	pCloseClipboard       = user32.NewProc("CloseClipboard")
	pEmptyClipboard       = user32.NewProc("EmptyClipboard")
	pSetClipboardData     = user32.NewProc("SetClipboardData")
	pGlobalAlloc          = kernel32.NewProc("GlobalAlloc")
	pGlobalLock           = kernel32.NewProc("GlobalLock")
	pGlobalUnlock         = kernel32.NewProc("GlobalUnlock")
	pRtlMoveMemory        = kernel32.NewProc("RtlMoveMemory")
)

type point struct{ X, Y int32 }
type msg struct {
	HWnd           uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	Pt             point
	LPrivate       uint32
}
type rect struct{ Left, Top, Right, Bottom int32 }
type wndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}
type browseInfo struct {
	HwndOwner      uintptr
	PidlRoot       uintptr
	PszDisplayName *uint16
	LpszTitle      *uint16
	UlFlags        uint32
	Lpfn           uintptr
	LParam         uintptr
	IImage         int32
}

type GUIApp struct {
	mu         sync.RWMutex
	cfg        *Config
	configPath string
	runtime    *ServerRuntime
	tunnel     *TunnelRuntime
	generation uint64

	hwnd            uintptr
	titleLabel      uintptr
	status          uintptr
	shareGroup      uintptr
	permGroup       uintptr
	serverGroup     uintptr
	activityGroup   uintptr
	workerAreaGroup uintptr
	workerPanel     uintptr
	tunnelGroup     uintptr
	agentGroup      uintptr
	tunnelStatus    uintptr
	tunnelIDEdit    uintptr
	apiKeyEdit      uintptr
	startTunnel     uintptr
	agentEnableCB   uintptr
	agentAPIKey     uintptr
	agentCountBtn   uintptr
	agentBackendBtn uintptr
	chatGPTLoginBtn uintptr
	agentModel      uintptr
	turboStatus     uintptr
	endpointLabel   uintptr
	roots           uintptr
	removeBtn       uintptr
	toggleBtn       uintptr
	readCB          uintptr
	writeCB         uintptr
	copyMoveCB      uintptr
	deleteCB        uintptr
	commandCB       uintptr
	backupCB        uintptr
	endpoint        uintptr
	startStop       uintptr
	logBox          uintptr

	opMu sync.Mutex

	workerMu      sync.Mutex
	workerWindows map[string]uintptr
	workerTitles  map[string]string
	workerOrder   []string
}

var app *GUIApp
var uiMu sync.Mutex
var uiQueue []func()

func main() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	_, _, _ = pSetProcessDpiAwarenessContext.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
	_, _, _ = pCoInitializeEx.Call(0, 2)                       // STA
	defer pCoUninitialize.Call()

	configPath := flag.String("config", portableConfigPath(), "path to configuration JSON")
	flag.Parse()
	cfg, err := LoadOrCreateConfig(*configPath)
	if err != nil {
		messageBox(0, "Local Workspace MCP", "Could not load configuration:\r\n\r\n"+err.Error(), MB_OK|MB_ICONERROR)
		return
	}
	app = &GUIApp{
		cfg: cfg, configPath: *configPath, runtime: NewServerRuntime(), tunnel: NewTunnelRuntime(),
		workerWindows: map[string]uintptr{}, workerTitles: map[string]string{},
	}
	if err := createMainWindow(); err != nil {
		messageBox(0, "Local Workspace MCP", err.Error(), MB_OK|MB_ICONERROR)
		return
	}
	app.refreshRootList()
	app.syncPermissionChecks()
	app.setRuntimeStatus()
	app.appendLog(fmt.Sprintf("Turbo MCP ready. %d MCP tools exposed. Batch I/O, RAM index, code symbols, Git/build/test, persistent shells and multi-chat agent jobs are available.", len(ToolDefinitions(cfg))))
	go app.autoDetectTunnel(false)

	pShowWindow.Call(app.hwnd, SW_SHOW)
	pUpdateWindow.Call(app.hwnd)
	var m msg
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func portableConfigPath() string {
	exe, err := os.Executable()
	if err == nil {
		base := os.Getenv("APPDATA")
		if base != "" {
			return filepath.Join(base, "LocalWorkspaceMCP", "config.json")
		}
		return filepath.Join(filepath.Dir(exe), "config.json")
	}
	return "config.json"
}

func createMainWindow() error {
	hinst, _, _ := pGetModuleHandleW.Call(0)
	cls := utf16("LocalWorkspaceMCPWindow")
	cur, _, _ := pLoadCursorW.Call(0, IDC_ARROW)
	wc := wndClassEx{CbSize: uint32(unsafe.Sizeof(wndClassEx{})), LpfnWndProc: syscall.NewCallback(wndProc), HInstance: hinst, HCursor: cur, HbrBackground: COLOR_WINDOW + 1, LpszClassName: cls}
	atom, _, e := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		return fmt.Errorf("RegisterClassExW failed: %v", e)
	}
	title := utf16("Local Workspace MCP Turbo")
	hwnd, _, e := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)), WS_OVERLAPPEDWINDOW|WS_VISIBLE, CW_USEDEFAULT, CW_USEDEFAULT, 1080, 900, 0, 0, hinst, 0)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW failed: %v", e)
	}
	app.hwnd = hwnd
	app.createControls()
	applyWindowIcon(hwnd)
	app.layout()
	return nil
}

func wndProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	switch message {
	case WM_COMMAND:
		id := int(uint16(wParam & 0xffff))
		code := int(uint16((wParam >> 16) & 0xffff))
		if app != nil {
			app.handleCommand(id, code)
		}
		return 0
	case WM_SIZE:
		if app != nil {
			app.layout()
		}
		return 0
	case WM_APP_UI:
		drainUI()
		return 0
	case WM_DESTROY:
		if app != nil {
			_ = app.saveTunnelFields()
			_ = app.saveAgentFields()
			go app.runtime.Stop(3 * time.Second)
			go app.tunnel.Stop(3 * time.Second)
		}
		pPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return r
}

func (a *GUIApp) createControls() {
	font, _, _ := pGetStockObject.Call(DEFAULT_GUI_FONT)
	// Group boxes and labels.
	a.shareGroup = createControl("BUTTON", "Shared folders", WS_CHILD|WS_VISIBLE|BS_GROUPBOX, 0, 0)
	a.permGroup = createControl("BUTTON", "Permissions", WS_CHILD|WS_VISIBLE|BS_GROUPBOX, 0, 0)
	a.serverGroup = createControl("BUTTON", "MCP server", WS_CHILD|WS_VISIBLE|BS_GROUPBOX, 0, 0)
	a.tunnelGroup = createControl("BUTTON", "Secure MCP Tunnel", WS_CHILD|WS_VISIBLE|BS_GROUPBOX, 0, 0)
	a.agentGroup = createControl("BUTTON", "Turbo / multi-agent", WS_CHILD|WS_VISIBLE|BS_GROUPBOX, 0, 0)
	a.activityGroup = createControl("BUTTON", "Activity", WS_CHILD|WS_VISIBLE|BS_GROUPBOX, 0, 0)
	a.workerAreaGroup = createControl("BUTTON", "Active workers", WS_CHILD|BS_GROUPBOX, 0, 0)
	a.workerPanel = createControl("STATIC", "", WS_CHILD|WS_CLIPCHILDREN|WS_CLIPSIBLINGS, 0, 0)
	a.titleLabel = createControl("STATIC", "Local Workspace MCP Turbo", WS_CHILD|WS_VISIBLE, 0, 0)
	a.status = createControl("STATIC", "Stopped", WS_CHILD|WS_VISIBLE, 0, 0)
	a.roots = createControl("LISTBOX", "", WS_CHILD|WS_VISIBLE|WS_TABSTOP|WS_VSCROLL|LBS_NOTIFY|LBS_NOINTEGRALHEIGHT|WS_BORDER, WS_EX_CLIENTEDGE, ID_ROOTS)
	a.removeBtn = createControl("BUTTON", "Remove", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON, 0, ID_REMOVE)
	a.toggleBtn = createControl("BUTTON", "Toggle Read/Write", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON, 0, ID_TOGGLE)
	createControl("BUTTON", "Add Folder...", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON, 0, ID_ADD)
	createControl("BUTTON", "Open Config Folder", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON, 0, ID_OPENCFG)

	a.readCB = createControl("BUTTON", "Read files", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_AUTOCHECKBOX, 0, ID_READ)
	a.writeCB = createControl("BUTTON", "Create / edit files", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_AUTOCHECKBOX, 0, ID_WRITE)
	a.copyMoveCB = createControl("BUTTON", "Copy / move / rename", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_AUTOCHECKBOX, 0, ID_COPYMOVE)
	a.deleteCB = createControl("BUTTON", "Delete files (high risk)", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_AUTOCHECKBOX, 0, ID_DELETE)
	a.commandCB = createControl("BUTTON", "Run commands (high risk)", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_AUTOCHECKBOX, 0, ID_COMMAND)
	a.backupCB = createControl("BUTTON", "Backup before overwrite", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_AUTOCHECKBOX, 0, ID_BACKUP)

	a.endpointLabel = createControl("STATIC", "Endpoint:", WS_CHILD|WS_VISIBLE, 0, 0)
	a.endpoint = createControl("EDIT", a.endpointURL(), WS_CHILD|WS_VISIBLE|WS_BORDER|ES_AUTOHSCROLL|ES_READONLY, WS_EX_CLIENTEDGE, ID_ENDPOINT)
	a.startStop = createControl("BUTTON", "Start Server", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON, 0, ID_STARTSTOP)
	a.tunnelStatus = createControl("STATIC", "Tunnel: stopped", WS_CHILD|WS_VISIBLE, 0, 0)
	a.tunnelIDEdit = createControl("EDIT", a.cfg.Tunnel.TunnelID, WS_CHILD|WS_VISIBLE|WS_TABSTOP|WS_BORDER|ES_AUTOHSCROLL, WS_EX_CLIENTEDGE, ID_TUNNEL_ID)
	apiPlain, _ := unprotectSecret(a.cfg.Tunnel.RuntimeAPIKeyProtected)
	a.apiKeyEdit = createControl("EDIT", apiPlain, WS_CHILD|WS_VISIBLE|WS_TABSTOP|WS_BORDER|ES_AUTOHSCROLL|ES_PASSWORD, WS_EX_CLIENTEDGE, ID_API_KEY)
	createControl("BUTTON", "Auto Detect", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON, 0, ID_DETECT_TUNNEL)
	a.startTunnel = createControl("BUTTON", "Start MCP + Tunnel", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON, 0, ID_START_TUNNEL)
	createControl("BUTTON", "OpenAI Tunnel Settings", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON, 0, ID_TUNNEL_SETTINGS)
	createControl("BUTTON", "Runtime API Keys", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON, 0, ID_API_KEYS)
	createControl("BUTTON", "ChatGPT Plugins", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON, 0, ID_CHATGPT_PLUGINS)
	createControl("BUTTON", "Tunnel /ui", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON, 0, ID_TUNNEL_UI)
	createControl("BUTTON", "Licenses", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON, 0, ID_LICENSES)
	a.agentEnableCB = createControl("BUTTON", "Enable optional API subagents (billed separately)", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_AUTOCHECKBOX, 0, ID_AGENT_ENABLE)
	agentPlain, _ := unprotectSecret(a.cfg.Agents.APIKeyProtected)
	a.agentAPIKey = createControl("EDIT", agentPlain, WS_CHILD|WS_VISIBLE|WS_TABSTOP|WS_BORDER|ES_AUTOHSCROLL|ES_PASSWORD, WS_EX_CLIENTEDGE, ID_AGENT_API_KEY)
	a.agentCountBtn = createControl("BUTTON", fmt.Sprintf("Workers: %d", a.cfg.Agents.MaxAgents), WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON, 0, ID_AGENT_COUNT)
	a.agentModel = createControl("EDIT", a.cfg.Agents.Model, WS_CHILD|WS_VISIBLE|WS_TABSTOP|WS_BORDER|ES_AUTOHSCROLL, WS_EX_CLIENTEDGE, ID_AGENT_MODEL)
	a.agentBackendBtn = createControl("BUTTON", "Backend: "+strings.Title(a.cfg.Agents.WorkerBackend), WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON, 0, ID_AGENT_BACKEND)
	a.chatGPTLoginBtn = createControl("BUTTON", "ChatGPT Login", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON, 0, ID_CHATGPT_LOGIN)
	a.turboStatus = createControl("STATIC", "Turbo: indexed batch I/O + parallel build/test + multi-chat agent bus", WS_CHILD|WS_VISIBLE, 0, 0)
	createControl("BUTTON", "Create Workers", WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON, 0, ID_OPEN_WORKERS)
	a.logBox = createControl("EDIT", "", WS_CHILD|WS_VISIBLE|WS_VSCROLL|WS_BORDER|ES_MULTILINE|ES_AUTOVSCROLL|ES_READONLY, WS_EX_CLIENTEDGE, ID_LOG)

	// Apply standard GUI font to every direct child we created.
	handles := []uintptr{a.titleLabel, a.status, a.shareGroup, a.permGroup, a.serverGroup, a.tunnelGroup, a.agentGroup, a.activityGroup, a.workerAreaGroup, a.workerPanel, a.endpointLabel, a.roots, a.removeBtn, a.toggleBtn, a.readCB, a.writeCB, a.copyMoveCB, a.deleteCB, a.commandCB, a.backupCB, a.endpoint, a.startStop, a.tunnelStatus, a.tunnelIDEdit, a.apiKeyEdit, a.startTunnel, a.agentEnableCB, a.agentAPIKey, a.agentCountBtn, a.agentBackendBtn, a.chatGPTLoginBtn, a.agentModel, a.turboStatus, a.logBox}
	for _, h := range handles {
		if h != 0 {
			pSendMessageW.Call(h, WM_SETFONT, font, 1)
		}
	}
	enable(a.removeBtn, false)
	enable(a.toggleBtn, false)
	setCheck(a.agentEnableCB, a.cfg.Agents.EnableAPIAgents)
}

func createControl(class, text string, style, exStyle uint32, id int) uintptr {
	c := utf16(class)
	t := utf16(text)
	h, _, _ := pCreateWindowExW.Call(uintptr(exStyle), uintptr(unsafe.Pointer(c)), uintptr(unsafe.Pointer(t)), uintptr(style), 0, 0, 10, 10, app.hwnd, uintptr(id), 0, 0)
	return h
}

func (a *GUIApp) layout() {
	if a.hwnd == 0 {
		return
	}
	if a.roots == 0 {
		return
	}
	var r rect
	pGetClientRect.Call(a.hwnd, uintptr(unsafe.Pointer(&r)))
	w := int(r.Right - r.Left)
	h := int(r.Bottom - r.Top)
	if w < 1020 {
		w = 1020
	}
	if h < 900 {
		h = 900
	}
	// Find controls with GetDlgItem to keep group/static handles out of app state.
	get := func(id int) uintptr { x, _, _ := user32.NewProc("GetDlgItem").Call(a.hwnd, uintptr(id)); return x }
	move := func(hwnd uintptr, x, y, cw, ch int) {
		if hwnd != 0 {
			pMoveWindow.Call(hwnd, uintptr(x), uintptr(y), uintptr(cw), uintptr(ch), 1)
		}
	}

	move(a.titleLabel, 20, 14, 260, 24)
	move(get(ID_LICENSES), w-255, 9, 110, 30)
	move(a.status, w-130, 14, 105, 24)
	move(a.shareGroup, 15, 45, w-30, 225)
	move(a.roots, 25, 70, w-50, 145)
	move(get(ID_ADD), 25, 225, 115, 30)
	move(a.removeBtn, 150, 225, 95, 30)
	move(a.toggleBtn, 255, 225, 150, 30)
	move(get(ID_OPENCFG), w-175, 225, 150, 30)

	move(a.permGroup, 15, 280, w-30, 95)
	move(a.readCB, 30, 305, 210, 25)
	move(a.writeCB, 280, 305, 210, 25)
	move(a.copyMoveCB, 530, 305, 220, 25)
	move(a.deleteCB, 30, 337, 210, 25)
	move(a.commandCB, 280, 337, 220, 25)
	move(a.backupCB, 530, 337, 220, 25)

	move(a.serverGroup, 15, 385, w-30, 70)
	move(a.endpointLabel, 30, 409, 60, 22)
	move(a.endpoint, 95, 405, w-300, 26)
	move(a.startStop, w-190, 402, 165, 32)

	move(a.tunnelGroup, 15, 465, w-30, 140)
	move(a.tunnelStatus, 30, 558, 250, 22)
	move(a.tunnelIDEdit, 205, 483, 360, 26)
	move(get(ID_DETECT_TUNNEL), 575, 481, 105, 30)
	move(get(ID_TUNNEL_SETTINGS), 690, 481, 165, 30)
	move(get(ID_TUNNEL_UI), 865, 481, 115, 30)
	move(a.apiKeyEdit, 205, 518, 360, 26)
	move(get(ID_API_KEYS), 575, 516, 140, 30)
	move(get(ID_CHATGPT_PLUGINS), 725, 516, 140, 30)
	move(a.startTunnel, 875, 551, 165, 32)
	move(createOrGetStatic(a.hwnd, 1060, "Tunnel ID"), 30, 486, 165, 22)
	move(createOrGetStatic(a.hwnd, 1061, "Runtime API key"), 30, 521, 165, 22)

	move(a.agentGroup, 15, 615, w-30, 115)
	move(a.agentEnableCB, 30, 640, 315, 25)
	move(createOrGetStatic(a.hwnd, 1075, "API key"), 360, 642, 55, 22)
	move(a.agentAPIKey, 420, 638, 300, 26)
	move(a.agentCountBtn, 730, 636, 125, 30)
	move(get(ID_OPEN_WORKERS), 865, 636, 160, 30)
	move(createOrGetStatic(a.hwnd, 1076, "Model"), 30, 681, 55, 22)
	move(a.agentModel, 90, 677, 210, 26)
	move(a.turboStatus, 320, 681, 285, 22)
	move(a.chatGPTLoginBtn, 615, 676, 145, 30)
	move(a.agentBackendBtn, 770, 676, 255, 30)

	move(a.activityGroup, 15, 740, w-30, h-755)
	move(a.logBox, 25, 762, w-50, h-790)
	move(a.workerAreaGroup, 15, 740, w-30, h-755)
	move(a.workerPanel, 25, 762, w-50, h-790)
	a.layoutWorkerWindows()
}

func (a *GUIApp) layoutWorkerWindows() {
	if a == nil || a.workerPanel == 0 {
		return
	}
	a.workerMu.Lock()
	order := append([]string(nil), a.workerOrder...)
	windows := make([]uintptr, 0, len(order))
	for _, id := range order {
		if hwnd := a.workerWindows[id]; hwnd != 0 {
			windows = append(windows, hwnd)
		}
	}
	a.workerMu.Unlock()

	active := len(windows) > 0
	if active {
		setText(a.workerAreaGroup, fmt.Sprintf("Active workers — %d", len(windows)))
		pShowWindow.Call(a.activityGroup, SW_HIDE)
		pShowWindow.Call(a.logBox, SW_HIDE)
		pShowWindow.Call(a.workerAreaGroup, SW_SHOW)
		pShowWindow.Call(a.workerPanel, SW_SHOW)
	} else {
		pShowWindow.Call(a.workerAreaGroup, SW_HIDE)
		pShowWindow.Call(a.workerPanel, SW_HIDE)
		pShowWindow.Call(a.activityGroup, SW_SHOW)
		pShowWindow.Call(a.logBox, SW_SHOW)
		return
	}

	var r rect
	pGetClientRect.Call(a.workerPanel, uintptr(unsafe.Pointer(&r)))
	w := int(r.Right - r.Left)
	h := int(r.Bottom - r.Top)
	if w < 1 || h < 1 {
		return
	}
	cols := len(windows)
	if cols > 4 {
		cols = 4
	}
	rows := (len(windows) + cols - 1) / cols
	gap := 4
	cellW := (w - gap*(cols-1)) / cols
	cellH := (h - gap*(rows-1)) / rows
	for i, hwnd := range windows {
		row := i / cols
		col := i % cols
		x := col * (cellW + gap)
		y := row * (cellH + gap)
		pMoveWindow.Call(hwnd, uintptr(x), uintptr(y), uintptr(cellW), uintptr(cellH), 1)
	}
}

func (a *GUIApp) handleCommand(id, code int) {
	switch id {
	case ID_ADD:
		if code == 0 {
			a.addFolder()
		}
	case ID_REMOVE:
		if code == 0 {
			a.removeSelectedFolder()
		}
	case ID_TOGGLE:
		if code == 0 {
			a.toggleSelectedMode()
		}
	case ID_OPENCFG:
		if code == 0 {
			a.openConfigFolder()
		}
	case ID_STARTSTOP:
		if code == 0 {
			a.toggleServer()
		}
	case ID_START_TUNNEL:
		if code == 0 {
			a.toggleTunnel()
		}
	case ID_DETECT_TUNNEL:
		if code == 0 {
			go a.autoDetectTunnel(true)
		}
	case ID_TUNNEL_SETTINGS:
		if code == 0 {
			a.openURL("https://platform.openai.com/settings/organization/tunnels")
		}
	case ID_API_KEYS:
		if code == 0 {
			a.openURL("https://platform.openai.com/settings/organization/api-keys")
		}
	case ID_CHATGPT_PLUGINS:
		if code == 0 {
			a.openURL("https://chatgpt.com/plugins")
		}
	case ID_TUNNEL_UI:
		if code == 0 {
			a.openURL("http://127.0.0.1:8080/ui")
		}
	case ID_LICENSES:
		if code == 0 {
			a.openLicenses()
		}
	case ID_AGENT_ENABLE:
		if code == 0 {
			a.saveAgentFields()
		}
	case ID_AGENT_COUNT:
		if code == 0 {
			a.cycleAgentCount()
		}
	case ID_AGENT_BACKEND:
		if code == 0 {
			a.cycleWorkerBackend()
		}
	case ID_CHATGPT_LOGIN:
		if code == 0 {
			a.openChatGPTLogin()
		}
	case ID_AGENT_API_KEY, ID_AGENT_MODEL:
		if code == 0 {
			a.saveAgentFields()
		}
	case ID_OPEN_WORKERS:
		if code == 0 {
			a.openWorkerChats()
		}
	case ID_ROOTS:
		if code == 1 {
			a.updateSelectionButtons()
		} // LBN_SELCHANGE
	case ID_READ, ID_WRITE, ID_COPYMOVE, ID_DELETE, ID_COMMAND, ID_BACKUP:
		if code == 0 {
			a.permissionsChanged()
		}
	}
}

func (a *GUIApp) endpointURL() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return "http://" + a.cfg.Listen + a.cfg.MCPPath
}
func (a *GUIApp) snapshotConfig() *Config {
	a.mu.RLock()
	defer a.mu.RUnlock()
	cp := *a.cfg
	cp.Roots = append([]RootConfig(nil), a.cfg.Roots...)
	return &cp
}

func postUI(fn func()) {
	if fn == nil || app == nil || app.hwnd == 0 {
		return
	}
	uiMu.Lock()
	uiQueue = append(uiQueue, fn)
	uiMu.Unlock()
	pPostMessageW.Call(app.hwnd, WM_APP_UI, 0, 0)
}
func drainUI() {
	uiMu.Lock()
	q := uiQueue
	uiQueue = nil
	uiMu.Unlock()
	for _, fn := range q {
		fn()
	}
}

func (a *GUIApp) appendLog(s string) {
	postUI(func() {
		if a.logBox == 0 {
			return
		}
		line := fmt.Sprintf("[%s] %s\r\n", time.Now().Format("15:04:05"), s)
		pSendMessageW.Call(a.logBox, EM_SETSEL, ^uintptr(0), ^uintptr(0))
		p := utf16(line)
		pSendMessageW.Call(a.logBox, EM_REPLACESEL, 0, uintptr(unsafe.Pointer(p)))
	})
}
func (a *GUIApp) setStatus(s string) { postUI(func() { setText(a.status, s) }) }

func (a *GUIApp) refreshRootList() {
	if a.roots == 0 {
		return
	}
	pSendMessageW.Call(a.roots, LB_RESETCONTENT, 0, 0)
	a.mu.RLock()
	roots := append([]RootConfig(nil), a.cfg.Roots...)
	a.mu.RUnlock()
	for _, r := range roots {
		mode := "Read only"
		if r.Mode == "readwrite" {
			mode = "Read + Write"
		}
		line := fmt.Sprintf("[%s]  %s  —  %s", mode, r.Name, r.Path)
		p := utf16(line)
		pSendMessageW.Call(a.roots, LB_ADDSTRING, 0, uintptr(unsafe.Pointer(p)))
	}
	a.updateSelectionButtons()
}
func (a *GUIApp) selectedIndex() int {
	r, _, _ := pSendMessageW.Call(a.roots, LB_GETCURSEL, 0, 0)
	if int32(r) == -1 {
		return -1
	}
	return int(r)
}
func (a *GUIApp) updateSelectionButtons() {
	ok := a.selectedIndex() >= 0
	enable(a.removeBtn, ok)
	enable(a.toggleBtn, ok)
}

func (a *GUIApp) addFolder() {
	path, ok := browseForFolder(a.hwnd)
	if !ok {
		return
	}
	a.setStatus("Checking folder...")
	go func() {
		abs, err := canonicalizeExistingPath(path)
		if err == nil {
			var st os.FileInfo
			st, err = os.Stat(abs)
			if err == nil && !st.IsDir() {
				err = fmt.Errorf("selected path is not a directory")
			}
		}
		if err != nil {
			postUI(func() { messageBox(a.hwnd, "Add Folder", err.Error(), MB_OK|MB_ICONERROR); a.setRuntimeStatus() })
			return
		}
		postUI(func() {
			a.mu.RLock()
			for _, r := range a.cfg.Roots {
				if strings.EqualFold(filepath.Clean(r.Path), filepath.Clean(abs)) {
					a.mu.RUnlock()
					messageBox(a.hwnd, "Add Folder", "This folder is already shared.", MB_OK|MB_ICONINFORMATION)
					a.setRuntimeStatus()
					return
				}
			}
			a.mu.RUnlock()
			mode := "readonly"
			if messageBox(a.hwnd, "Folder access", "Allow MCP tools to create and edit files in this folder?\r\n\r\nYes = Read + Write\r\nNo = Read only", MB_YESNO|MB_ICONQUESTION) == IDYES {
				mode = "readwrite"
			}
			a.mu.Lock()
			name := uniqueRootName(a.cfg.Roots, filepath.Base(abs))
			a.cfg.Roots = append(a.cfg.Roots, RootConfig{Name: name, Path: abs, Mode: mode})
			a.generation++
			gen := a.generation
			a.mu.Unlock()
			a.refreshRootList()
			a.saveAndApplyAsync(gen, "Added folder: "+abs)
		})
	}()
}

func uniqueRootName(roots []RootConfig, base string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = "Folder"
	}
	used := map[string]bool{}
	for _, r := range roots {
		used[strings.ToLower(r.Name)] = true
	}
	if !used[strings.ToLower(base)] {
		return base
	}
	for i := 2; ; i++ {
		n := fmt.Sprintf("%s-%d", base, i)
		if !used[strings.ToLower(n)] {
			return n
		}
	}
}

func (a *GUIApp) removeSelectedFolder() {
	idx := a.selectedIndex()
	if idx < 0 {
		return
	}
	a.mu.RLock()
	if idx >= len(a.cfg.Roots) {
		a.mu.RUnlock()
		return
	}
	r := a.cfg.Roots[idx]
	a.mu.RUnlock()
	if messageBox(a.hwnd, "Remove Folder", "Stop sharing this folder?\r\n\r\n"+r.Path, MB_YESNO|MB_ICONQUESTION) != IDYES {
		return
	}
	a.mu.Lock()
	a.cfg.Roots = append(a.cfg.Roots[:idx], a.cfg.Roots[idx+1:]...)
	a.generation++
	gen := a.generation
	a.mu.Unlock()
	a.refreshRootList()
	a.saveAndApplyAsync(gen, "Removed folder: "+r.Path)
}
func (a *GUIApp) toggleSelectedMode() {
	idx := a.selectedIndex()
	if idx < 0 {
		return
	}
	a.mu.Lock()
	if idx >= len(a.cfg.Roots) {
		a.mu.Unlock()
		return
	}
	r := &a.cfg.Roots[idx]
	if r.Mode == "readwrite" {
		r.Mode = "readonly"
	} else {
		r.Mode = "readwrite"
	}
	msg := fmt.Sprintf("Changed %s to %s", r.Path, r.Mode)
	a.generation++
	gen := a.generation
	a.mu.Unlock()
	a.refreshRootList()
	a.saveAndApplyAsync(gen, msg)
}

func (a *GUIApp) syncPermissionChecks() {
	setCheck(a.readCB, a.cfg.Permissions.Read)
	setCheck(a.writeCB, a.cfg.Permissions.Write)
	setCheck(a.copyMoveCB, a.cfg.Permissions.CopyMove)
	setCheck(a.deleteCB, a.cfg.Permissions.Delete)
	setCheck(a.commandCB, a.cfg.Permissions.RunCommands)
	setCheck(a.backupCB, a.cfg.BackupBeforeOverwrite)
}
func (a *GUIApp) permissionsChanged() {
	a.mu.Lock()
	a.cfg.Permissions.Read = isChecked(a.readCB)
	a.cfg.Permissions.Write = isChecked(a.writeCB)
	a.cfg.Permissions.CopyMove = isChecked(a.copyMoveCB)
	a.cfg.Permissions.Delete = isChecked(a.deleteCB)
	a.cfg.Permissions.RunCommands = isChecked(a.commandCB)
	a.cfg.BackupBeforeOverwrite = isChecked(a.backupCB)
	a.generation++
	gen := a.generation
	a.mu.Unlock()
	a.saveAndApplyAsync(gen, "Permissions updated")
}

func (a *GUIApp) saveAndApplyAsync(gen uint64, message string) {
	cfg := a.snapshotConfig()
	go func() {
		a.opMu.Lock()
		defer a.opMu.Unlock()
		a.mu.RLock()
		current := a.generation
		a.mu.RUnlock()
		if gen < current {
			return
		}
		if err := SaveConfig(a.configPath, cfg); err != nil {
			a.appendLog("ERROR saving config: " + err.Error())
			return
		}
		a.appendLog(message)
		if a.runtime.IsRunning() {
			a.setStatus("Restarting server...")
			if err := a.runtime.Restart(cfg, a.appendLog); err != nil {
				a.appendLog("ERROR restarting server: " + err.Error())
			} else {
				a.appendLog("Server restarted with updated configuration.")
			}
		}
		a.setRuntimeStatus()
	}()
}

func (a *GUIApp) toggleServer() {
	if a.runtime.IsRunning() {
		a.setStatus("Stopping...")
		enable(a.startStop, false)
		go func() {
			a.opMu.Lock()
			defer a.opMu.Unlock()
			err := a.runtime.Stop(5 * time.Second)
			if err != nil {
				a.appendLog("Stop warning: " + err.Error())
			} else {
				a.appendLog("Server stopped.")
			}
			a.setRuntimeStatus()
		}()
		return
	}
	a.setStatus("Starting...")
	enable(a.startStop, false)
	_ = a.saveAgentFields()
	cfg := a.snapshotConfig()
	go func() {
		a.opMu.Lock()
		defer a.opMu.Unlock()
		if err := SaveConfig(a.configPath, cfg); err != nil {
			a.appendLog("ERROR saving config: " + err.Error())
			a.setRuntimeStatus()
			return
		}
		if err := a.runtime.Start(cfg, a.appendLog); err != nil {
			a.appendLog("ERROR starting server: " + err.Error())
		} else {
			a.appendLog("Server started at " + a.endpointURL())
			if len(cfg.Roots) == 0 {
				a.appendLog("WARNING: no folders are shared yet.")
			}
		}
		a.setRuntimeStatus()
	}()
}
func (a *GUIApp) setRuntimeStatus() {
	running := a.runtime.IsRunning()
	tunnelRunning := a.tunnel != nil && a.tunnel.IsRunning()
	postUI(func() {
		if running {
			setText(a.status, "MCP running")
			setText(a.startStop, "Stop Server")
		} else {
			setText(a.status, "Stopped")
			setText(a.startStop, "Start Server")
		}
		if tunnelRunning {
			setText(a.tunnelStatus, "Tunnel: connected")
			setText(a.startTunnel, "Stop Tunnel")
		} else {
			setText(a.tunnelStatus, "Tunnel: stopped")
			setText(a.startTunnel, "Start MCP + Tunnel")
		}
		enable(a.startStop, true)
		enable(a.startTunnel, true)
		setText(a.endpoint, a.endpointURL())
	})
}
func (a *GUIApp) openConfigFolder() {
	dir := filepath.Dir(a.configPath)
	go func() {
		verb := utf16("open")
		file := utf16("explorer.exe")
		arg := utf16(dir)
		pShellExecuteW.Call(a.hwnd, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)), uintptr(unsafe.Pointer(arg)), 0, 0, SW_SHOW)
	}()
}

func browseForFolder(owner uintptr) (string, bool) {
	display := make([]uint16, 260)
	title := utf16("Select a folder to share with MCP")
	bi := browseInfo{HwndOwner: owner, PszDisplayName: &display[0], LpszTitle: title, UlFlags: BIF_RETURNONLYFSDIRS | BIF_EDITBOX | BIF_NEWDIALOGSTYLE}
	pidl, _, _ := pSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return "", false
	}
	defer pCoTaskMemFree.Call(pidl)
	buf := make([]uint16, 32768)
	ok, _, _ := pSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(&buf[0])))
	if ok == 0 {
		return "", false
	}
	return syscall.UTF16ToString(buf), true
}
func messageBox(owner uintptr, title, text string, flags uint32) int {
	t := utf16(title)
	x := utf16(text)
	r, _, _ := pMessageBoxW.Call(owner, uintptr(unsafe.Pointer(x)), uintptr(unsafe.Pointer(t)), uintptr(flags))
	return int(r)
}
func utf16(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }
func setText(hwnd uintptr, s string) {
	if hwnd == 0 {
		return
	}
	p := utf16(s)
	pSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(p)))
}
func enable(hwnd uintptr, on bool) {
	v := uintptr(0)
	if on {
		v = 1
	}
	pEnableWindow.Call(hwnd, v)
}
func setCheck(hwnd uintptr, on bool) {
	v := uintptr(0)
	if on {
		v = BST_CHECKED
	}
	pSendMessageW.Call(hwnd, BM_SETCHECK, v, 0)
}
func isChecked(hwnd uintptr) bool {
	r, _, _ := pSendMessageW.Call(hwnd, BM_GETCHECK, 0, 0)
	return r == BST_CHECKED
}

func getText(hwnd uintptr) string {
	if hwnd == 0 {
		return ""
	}
	n, _, _ := pGetWindowTextLengthW.Call(hwnd)
	buf := make([]uint16, int(n)+2)
	pGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return strings.TrimSpace(syscall.UTF16ToString(buf))
}

func createOrGetStatic(parent uintptr, id int, text string) uintptr {
	pGetDlgItem := user32.NewProc("GetDlgItem")
	h, _, _ := pGetDlgItem.Call(parent, uintptr(id))
	if h != 0 {
		return h
	}
	h = createControl("STATIC", text, WS_CHILD|WS_VISIBLE, 0, id)
	font, _, _ := pGetStockObject.Call(DEFAULT_GUI_FONT)
	pSendMessageW.Call(h, WM_SETFONT, font, 1)
	return h
}

func (a *GUIApp) saveTunnelFields() error {
	id := getText(a.tunnelIDEdit)
	key := getText(a.apiKeyEdit)
	if id != "" && !tunnelIDRe.MatchString(id) {
		return fmt.Errorf("Tunnel ID must look like tunnel_ followed by 32 lowercase hexadecimal characters")
	}
	protected, err := protectSecret(key)
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg.Tunnel.TunnelID = id
	a.cfg.Tunnel.RuntimeAPIKeyProtected = protected
	a.generation++
	cfg := cloneConfigPortable(a.cfg)
	a.mu.Unlock()
	return SaveConfig(a.configPath, cfg)
}

func (a *GUIApp) autoDetectTunnel(showMessage bool) {
	id, key, source := DetectTunnelCredentials()
	postUI(func() {
		if id != "" {
			setText(a.tunnelIDEdit, id)
		}
		if key != "" {
			setText(a.apiKeyEdit, key)
		}
		if id == "" && key == "" {
			a.appendLog("Auto Detect: no tunnel credentials found locally. Use the OpenAI setup buttons once.")
			if showMessage {
				messageBox(a.hwnd, "Tunnel Auto Detect", "No local tunnel credentials were found.\r\n\r\nOpenAI currently requires a tunnel ID and a Runtime API key; browser sign-in alone does not issue the daemon key. Use OpenAI Tunnel Settings and Runtime API Keys once, then paste/save them here.", MB_OK|MB_ICONINFORMATION)
			}
			return
		}
		_ = a.saveTunnelFields()
		a.appendLog("Auto Detect imported tunnel settings from: " + source)
		if showMessage {
			messageBox(a.hwnd, "Tunnel Auto Detect", "Imported available tunnel settings from:\r\n"+source, MB_OK|MB_ICONINFORMATION)
		}
	})
}

func (a *GUIApp) toggleTunnel() {
	if a.tunnel.IsRunning() {
		setText(a.startTunnel, "Stopping...")
		go func() { _ = a.tunnel.Stop(3 * time.Second); a.setRuntimeStatus() }()
		return
	}
	if err := a.saveTunnelFields(); err != nil {
		messageBox(a.hwnd, "Secure MCP Tunnel", err.Error(), MB_OK|MB_ICONERROR)
		return
	}
	_ = a.saveAgentFields()
	cfg := a.snapshotConfig()
	go func() {
		if !a.runtime.IsRunning() {
			if err := a.runtime.Start(cfg, a.appendLog); err != nil {
				a.appendLog("ERROR starting MCP server: " + err.Error())
				a.setRuntimeStatus()
				return
			}
			a.appendLog("MCP server started automatically at " + a.endpointURL())
		}
		if err := a.tunnel.Start(cfg, a.endpointURL(), a.appendLog); err != nil {
			a.appendLog("ERROR starting tunnel: " + err.Error())
			postUI(func() { messageBox(a.hwnd, "Secure MCP Tunnel", err.Error(), MB_OK|MB_ICONERROR) })
		}
		a.setRuntimeStatus()
	}()
}

func (a *GUIApp) openLicenses() {
	path, err := extractLicenseBundle()
	if err != nil {
		messageBox(a.hwnd, "Licenses", err.Error(), MB_OK|MB_ICONERROR)
		return
	}
	go exec.Command("notepad.exe", path).Start()
}

func (a *GUIApp) openURL(url string) {
	go func() {
		verb := utf16("open")
		target := utf16(url)
		pShellExecuteW.Call(a.hwnd, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(target)), 0, 0, 0, SW_SHOW)
	}()
}

func (a *GUIApp) saveAgentFields() error {
	key := getText(a.agentAPIKey)
	protected, err := protectSecret(key)
	if err != nil {
		return err
	}
	model := strings.TrimSpace(getText(a.agentModel))
	if model == "" {
		model = "gpt-5.6-luna"
		setText(a.agentModel, model)
	}
	a.mu.Lock()
	a.cfg.Agents.EnableAPIAgents = isChecked(a.agentEnableCB)
	a.cfg.Agents.APIKeyProtected = protected
	a.cfg.Agents.Model = model
	a.generation++
	cfg := cloneConfigPortable(a.cfg)
	a.mu.Unlock()
	return SaveConfig(a.configPath, cfg)
}

func (a *GUIApp) cycleAgentCount() {
	a.mu.Lock()
	n := a.cfg.Agents.MaxAgents
	switch n {
	case 2:
		n = 4
	case 4:
		n = 8
	case 8:
		n = 2
	default:
		n = 2
	}
	a.cfg.Agents.MaxAgents = n
	a.cfg.Agents.MaxTotalOutputTokens = n * a.cfg.Agents.MaxOutputTokens
	cfg := cloneConfigPortable(a.cfg)
	a.mu.Unlock()
	setText(a.agentCountBtn, fmt.Sprintf("Workers: %d", n))
	_ = SaveConfig(a.configPath, cfg)
	a.appendLog(fmt.Sprintf("Worker count set to %d.", n))
}

func (a *GUIApp) cycleWorkerBackend() {
	a.mu.Lock()
	backend := normalizeWorkerBackend(a.cfg.Agents.WorkerBackend)
	switch backend {
	case "hybrid":
		backend = "api"
	case "api":
		backend = "webview"
	default:
		backend = "hybrid"
	}
	a.cfg.Agents.WorkerBackend = backend
	a.generation++
	cfg := cloneConfigPortable(a.cfg)
	a.mu.Unlock()
	setText(a.agentBackendBtn, "Backend: "+strings.Title(backend))
	_ = SaveConfig(a.configPath, cfg)
	a.appendLog("Worker backend set to " + backend + ".")
}

func (a *GUIApp) openChatGPTLogin() {
	a.appendLog("Opening persistent ChatGPT worker login WebView...")
	go func() {
		if err := openChatGPTLoginWebView(); err != nil {
			a.appendLog("ChatGPT login WebView failed: " + err.Error())
			return
		}
		a.appendLog("ChatGPT login WebView closed. The same profile is reused by worker windows.")
	}()
}

func (a *GUIApp) openWorkerChats() {
	_ = a.saveAgentFields()
	a.mu.RLock()
	n := a.cfg.Agents.MaxAgents
	backend := normalizeWorkerBackend(a.cfg.Agents.WorkerBackend)
	root := ""
	if len(a.cfg.Roots) > 0 {
		root = a.cfg.Roots[0].Name
	}
	cfg := cloneConfigPortable(a.cfg)
	a.mu.RUnlock()
	if root == "" {
		messageBox(a.hwnd, "Create Workers", "Add at least one shared folder first.", MB_OK|MB_ICONERROR)
		return
	}
	if n < 1 {
		n = 1
	}
	if n > 8 {
		n = 8
	}
	go func() {
		if err := cfg.Prepare(); err != nil {
			a.appendLog("Worker launch config error: " + err.Error())
			return
		}
		srv := NewServer(cfg)
		result, err := srv.toolAgentWorkersLaunch(map[string]any{"root": root, "count": float64(n), "backend": backend})
		if err != nil {
			a.appendLog("Worker launch failed: " + err.Error())
			return
		}
		b, _ := json.Marshal(result)
		a.appendLog("Workers launched: " + string(b))
	}()
}

func setClipboardText(text string) error {
	r, _, e := pOpenClipboard.Call(0)
	if r == 0 {
		return fmt.Errorf("OpenClipboard: %v", e)
	}
	defer pCloseClipboard.Call()
	pEmptyClipboard.Call()
	u, err := syscall.UTF16FromString(text)
	if err != nil {
		return err
	}
	sz := uintptr(len(u) * 2)
	h, _, e := pGlobalAlloc.Call(0x0002, sz)
	if h == 0 {
		return fmt.Errorf("GlobalAlloc: %v", e)
	}
	ptr, _, e := pGlobalLock.Call(h)
	if ptr == 0 {
		return fmt.Errorf("GlobalLock: %v", e)
	}
	if len(u) > 0 {
		pRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&u[0])), sz)
	}
	pGlobalUnlock.Call(h)
	r, _, e = pSetClipboardData.Call(13, h)
	if r == 0 {
		return fmt.Errorf("SetClipboardData: %v", e)
	}
	return nil
}

type gzipResponseWriter struct {
	http.ResponseWriter
	gz *gzip.Writer
}

func (g gzipResponseWriter) Write(b []byte) (int, error) { return g.gz.Write(b) }

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		if strings.Contains(strings.ToLower(r.Header.Get("Accept-Encoding")), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Add("Vary", "Accept-Encoding")
			gz := gzip.NewWriter(w)
			defer gz.Close()
			next.ServeHTTP(gzipResponseWriter{ResponseWriter: w, gz: gz}, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}
