//go:build windows

package oc

import (
	"context"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// The research_fetch approval dialog on Windows: a plain Windows message box
// (user32 MessageBoxW), shown by oc.exe itself – no extra process, no
// PowerShell. Yes = allow, No = deny; No is the default button, so a stray
// Enter never allows anything.

var (
	user32                = syscall.NewLazyDLL("user32.dll")
	procMessageBoxW       = user32.NewProc("MessageBoxW")
	procEnumThreadWindows = user32.NewProc("EnumThreadWindows")
	procPostMessageW      = user32.NewProc("PostMessageW")
	procSetDpiAwareness   = user32.NewProc("SetProcessDpiAwarenessContext")
)

const (
	mbYesNo         = 0x00000004
	mbIconQuestion  = 0x00000020
	mbDefButton2    = 0x00000100
	mbSetForeground = 0x00010000
	mbTopmost       = 0x00040000
	idYes           = 6
	idNo            = 7
	wmCommand       = 0x0111
)

var (
	dpiOnce sync.Once
	// answerNo presses "No" in a window (EnumThreadWindows callback).
	// Created once: a process can only create a limited number of callbacks.
	answerNo = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		_, _, _ = procPostMessageW.Call(hwnd, wmCommand, idNo, 0)
		return 1
	})
)

// DialogAsk returns an AskFunc that shows a Windows message box. stateDir is
// not used: Windows centres the box on the screen.
func DialogAsk(string) (AskFunc, string) {
	if err := procMessageBoxW.Find(); err != nil {
		return nil, "no Windows desktop (" + err.Error() + ")"
	}
	dpiOnce.Do(func() {
		// sharp text with display scaling (per-monitor v2, Windows 10 1703+)
		if procSetDpiAwareness.Find() == nil {
			_, _, _ = procSetDpiAwareness.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4
		}
	})
	return func(ctx context.Context, req ApprovalRequest) bool {
		// stripInvisible removed all control characters, so no NUL either
		title, err1 := syscall.UTF16PtrFromString(dialogTitle(req))
		text, err2 := syscall.UTF16PtrFromString(PlainDialogText(req))
		if err1 != nil || err2 != nil {
			return false
		}
		tid := make(chan uintptr, 1)
		answer := make(chan bool, 1)
		go func() {
			// the box belongs to this OS thread; the thread ends with the goroutine
			runtime.LockOSThread()
			id, _, _ := procGetCurrentThreadId.Call()
			tid <- id
			r, _, _ := procMessageBoxW.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)),
				mbYesNo|mbIconQuestion|mbDefButton2|mbSetForeground|mbTopmost)
			answer <- r == idYes
		}()
		id := <-tid
		select {
		case ok := <-answer:
			return ok
		case <-ctx.Done():
		}
		// withdrawn by the fetcher: press "No" until the box is gone (it may
		// not even be on screen yet)
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for {
			_, _, _ = procEnumThreadWindows.Call(id, answerNo, 0)
			select {
			case <-answer:
				return false
			case <-tick.C:
			}
		}
	}, ""
}

// DialogInfo describes the approval dialog for `oc doctor`.
func DialogInfo(string) string {
	if _, why := DialogAsk(""); why != "" {
		return "none (" + why + ") – use 'oc approvals'"
	}
	return "Windows message box (shown by oc.exe itself)"
}
