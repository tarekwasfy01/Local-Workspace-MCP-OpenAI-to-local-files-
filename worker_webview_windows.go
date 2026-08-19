//go:build windows

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
)

const (
	workerEmbedStyle = WS_CHILD | WS_VISIBLE | 0x02000000 | 0x04000000 // CLIPCHILDREN | CLIPSIBLINGS
	SW_HIDE          = 0
)

var (
	pSetParent         = user32.NewProc("SetParent")
	pGetWindowLongPtrW = user32.NewProc("GetWindowLongPtrW")
	pSetWindowLongPtrW = user32.NewProc("SetWindowLongPtrW")
	workerRegistry     = struct {
		sync.Mutex
		views map[string]*embeddedWorker
	}{views: map[string]*embeddedWorker{}}
)

type embeddedWorker struct {
	spec WorkerViewLaunch
	view webview2.WebView
	hwnd uintptr
}

// openChatGPTLoginWebView intentionally stays a normal large standalone
// WebView. It shares the exact same persistent WebView2 profile as embedded
// workers, so a single sign-in is reused by every worker thereafter.
func openChatGPTLoginWebView() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	_, _, _ = pCoInitializeEx.Call(0, 2)
	defer pCoUninitialize.Call()

	profileDir := filepath.Join(appDataDir(), "worker-webview-profile")
	if err := os.MkdirAll(profileDir, 0700); err != nil {
		return err
	}
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     false,
		AutoFocus: true,
		DataPath:  profileDir,
		WindowOptions: webview2.WindowOptions{
			Title:  "ChatGPT Worker Login",
			Width:  1180,
			Height: 820,
			IconId: 0,
			Center: true,
		},
	})
	if w == nil {
		return fmt.Errorf("WebView2 could not be created; ensure the Microsoft Edge WebView2 Runtime is installed")
	}
	defer w.Destroy()
	applyWindowIcon(uintptr(w.Window()))
	w.SetSize(1180, 820, webview2.HintNone)
	w.Navigate("https://chatgpt.com/")
	w.Run()
	return nil
}

func workerBootstrapScript(instruction, token string) string {
	promptJSON, _ := json.Marshal(instruction)
	tokenJSON, _ := json.Marshal(token)
	return fmt.Sprintf(`(function(){
      const PROMPT=%s;
      const TOKEN=%s;
      const STORE='local-mcp-worker-sent:'+TOKEN;
      if (window.__localMcpWorkerBootstrapInstalled) return;
      window.__localMcpWorkerBootstrapInstalled=true;

      function visible(el){
        if(!el) return false;
        const r=el.getBoundingClientRect();
        const s=getComputedStyle(el);
        return r.width>1 && r.height>1 && s.visibility!=='hidden' && s.display!=='none';
      }
      function composer(){
        const candidates=[
          document.querySelector('#prompt-textarea'),
          document.querySelector('textarea[placeholder]'),
          ...document.querySelectorAll('div[contenteditable="true"]')
        ];
        return candidates.find(visible) || null;
      }
      function setComposer(el,text){
        el.focus();
        if(el instanceof HTMLTextAreaElement || el instanceof HTMLInputElement){
          const proto=el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
          const setter=Object.getOwnPropertyDescriptor(proto,'value')?.set;
          if(setter) setter.call(el,text); else el.value=text;
          el.dispatchEvent(new Event('input',{bubbles:true}));
          el.dispatchEvent(new Event('change',{bubbles:true}));
          return;
        }
        el.replaceChildren();
        const p=document.createElement('p');
        p.textContent=text;
        el.appendChild(p);
        try{
          el.dispatchEvent(new InputEvent('input',{bubbles:true,inputType:'insertText',data:text}));
        }catch(_){
          el.dispatchEvent(new Event('input',{bubbles:true}));
        }
      }
      function sendButton(){
        const selectors=[
          'button[data-testid="send-button"]',
          'button[aria-label="Send prompt"]',
          'button[aria-label="Send message"]',
          'button[aria-label="Senden"]',
          'button[aria-label*="Send"]',
          'button[aria-label*="Senden"]'
        ];
        for(const q of selectors){
          const b=document.querySelector(q);
          if(visible(b) && !b.disabled) return b;
        }
        return null;
      }
      function tryStart(){
        if(location.hostname!=='chatgpt.com' && !location.hostname.endsWith('.chatgpt.com')) return;
        if(sessionStorage.getItem(STORE)==='1') return;
        const el=composer();
        if(!el) return;
        const current=(el.innerText||el.value||el.textContent||'').trim();
        if(current && current!==PROMPT.trim()) return;
        if(current!==PROMPT.trim()) setComposer(el,PROMPT);
        setTimeout(function(){
          const b=sendButton();
          if(!b) return;
          sessionStorage.setItem(STORE,'1');
          b.click();
        },700);
      }
      setInterval(tryStart,900);
      addEventListener('load',tryStart);
      document.addEventListener('visibilitychange',()=>{if(!document.hidden)tryStart();});
      setTimeout(tryStart,250);
    })();`, string(promptJSON), string(tokenJSON))
}

// openEmbeddedWorkerWebView creates a normal WebView2 host on its own STA
// thread, then reparents the host window into the worker strip at the bottom of
// the main GUI. Reparenting keeps go-webview2's own message loop intact while
// allowing several workers to be tiled side-by-side.
func openEmbeddedWorkerWebView(spec WorkerViewLaunch, workerNumber int) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	_, _, _ = pCoInitializeEx.Call(0, 2)
	defer pCoUninitialize.Call()

	profileDir := filepath.Join(appDataDir(), "worker-webview-profile")
	if err := os.MkdirAll(profileDir, 0700); err != nil {
		return err
	}

	title := fmt.Sprintf("Worker %d · %s", workerNumber, spec.Title)
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     false,
		AutoFocus: false,
		DataPath:  profileDir,
		WindowOptions: webview2.WindowOptions{
			Title:  title,
			Width:  500,
			Height: 230,
			IconId: 0,
			Center: false,
		},
	})
	if w == nil {
		return fmt.Errorf("WebView2 could not be created; ensure the Microsoft Edge WebView2 Runtime is installed")
	}
	defer w.Destroy()
	hwnd := uintptr(w.Window())
	applyWindowIcon(hwnd)
	pShowWindow.Call(hwnd, SW_HIDE)

	token := fmt.Sprintf("%s-%s-%d", spec.WorkerID, spec.TaskID, time.Now().UnixNano())
	w.Init(workerBootstrapScript(spec.Instruction, token))
	w.Navigate("https://chatgpt.com/")

	entry := &embeddedWorker{spec: spec, view: w, hwnd: hwnd}
	workerRegistry.Lock()
	workerRegistry.views[spec.WorkerID] = entry
	workerRegistry.Unlock()

	attached := make(chan bool, 1)
	postUI(func() {
		attached <- attachWorkerWindow(spec, hwnd)
	})
	if !<-attached {
		workerRegistry.Lock()
		delete(workerRegistry.views, spec.WorkerID)
		workerRegistry.Unlock()
		return fmt.Errorf("main GUI worker panel is unavailable")
	}

	w.Run()

	workerRegistry.Lock()
	delete(workerRegistry.views, spec.WorkerID)
	workerRegistry.Unlock()
	postUI(func() { detachWorkerWindow(spec.WorkerID) })
	return nil
}

func attachWorkerWindow(spec WorkerViewLaunch, hwnd uintptr) bool {
	if app == nil || app.hwnd == 0 || app.workerPanel == 0 || hwnd == 0 {
		return false
	}
	// Convert the top-level WebView host to a borderless child. MoveWindow later
	// emits WM_SIZE, and go-webview2 resizes the underlying WebView2 controller.
	pShowWindow.Call(hwnd, SW_HIDE)
	pSetWindowLongPtrW.Call(hwnd, ^uintptr(15), uintptr(workerEmbedStyle)) // GWL_STYLE = -16
	parent, _, _ := pSetParent.Call(hwnd, app.workerPanel)
	_ = parent
	app.workerMu.Lock()
	if app.workerWindows == nil {
		app.workerWindows = map[string]uintptr{}
	}
	app.workerWindows[spec.WorkerID] = hwnd
	app.workerTitles[spec.WorkerID] = spec.Title
	app.workerOrder = append(app.workerOrder, spec.WorkerID)
	app.workerMu.Unlock()
	app.layoutWorkerWindows()
	pShowWindow.Call(hwnd, SW_SHOW)
	return true
}

func detachWorkerWindow(workerID string) {
	if app == nil {
		return
	}
	app.workerMu.Lock()
	delete(app.workerWindows, workerID)
	delete(app.workerTitles, workerID)
	out := app.workerOrder[:0]
	for _, id := range app.workerOrder {
		if id != workerID {
			out = append(out, id)
		}
	}
	app.workerOrder = out
	app.workerMu.Unlock()
	app.layoutWorkerWindows()
}

// workerTaskFinished is called only after agent_task_submit has durably written
// the result and marked the task complete/failed. A small delay gives ChatGPT a
// chance to render the tool response before its compact worker WebView closes.
func workerTaskFinished(workerID, jobID, taskID string) {
	if workerID == "" {
		return
	}
	go func() {
		time.Sleep(1800 * time.Millisecond)
		workerRegistry.Lock()
		entry := workerRegistry.views[workerID]
		workerRegistry.Unlock()
		if entry == nil {
			return
		}
		if jobID != "" && entry.spec.JobID != "" && entry.spec.JobID != jobID {
			return
		}
		if taskID != "" && entry.spec.TaskID != "" && entry.spec.TaskID != taskID {
			return
		}
		entry.view.Terminate()
	}()
}

func launchEmbeddedWorkerWebViews(specs []WorkerViewLaunch) error {
	if len(specs) < 1 {
		return fmt.Errorf("at least one worker instruction is required")
	}
	if len(specs) > 8 {
		specs = specs[:8]
	}
	for i := range specs {
		spec := specs[i]
		workerNumber := i + 1
		go func() {
			if err := openEmbeddedWorkerWebView(spec, workerNumber); err != nil {
				if app != nil {
					app.appendLog(fmt.Sprintf("Embedded worker %s failed: %v", spec.WorkerID, err))
				}
			}
		}()
		if i+1 < len(specs) {
			time.Sleep(900 * time.Millisecond)
		}
	}
	return nil
}

// Compatibility helpers retained for manual/older callers. New Agent Bus
// launches use launchEmbeddedWorkerWebViews so workers can be closed by ID.
func launchVisibleWorkerWebViewPrompts(instructions []string) error {
	specs := make([]WorkerViewLaunch, 0, len(instructions))
	for i, instruction := range instructions {
		specs = append(specs, WorkerViewLaunch{
			WorkerID:    fmt.Sprintf("compat_worker_%d_%d", i+1, time.Now().UnixNano()),
			Title:       fmt.Sprintf("Worker %d", i+1),
			Instruction: instruction,
		})
	}
	return launchEmbeddedWorkerWebViews(specs)
}

func launchVisibleWorkerWebViews(count int, instruction string) error {
	if count < 1 {
		return fmt.Errorf("worker count must be at least 1")
	}
	if count > 8 {
		count = 8
	}
	instructions := make([]string, count)
	for i := range instructions {
		instructions[i] = instruction
	}
	return launchVisibleWorkerWebViewPrompts(instructions)
}

// Keep unsafe referenced for the Windows fallback/API compatibility surface in
// this file's imports across Go versions.
var _ = unsafe.Pointer(nil)
