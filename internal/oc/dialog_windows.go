//go:build windows

package oc

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// The research_fetch approval dialog on Windows, shown by ocbox.exe itself – no
// extra process, no PowerShell: a TaskDialog (comctl32 v6, see
// taskdialog_windows.go) with "Allow"/"Deny", or where that is not available
// a plain message box (user32 MessageBoxW) with Yes/No. Deny/No is the
// default button, so a stray Enter never allows anything.

var (
	user32                = syscall.NewLazyDLL("user32.dll")
	procMessageBoxW       = user32.NewProc("MessageBoxW")
	procEnumThreadWindows = user32.NewProc("EnumThreadWindows")
	procPostMessageW      = user32.NewProc("PostMessageW")
	procSetDpiAwareness   = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetWindowsHookExW = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHook = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx    = user32.NewProc("CallNextHookEx")
	procGetWindowRect     = user32.NewProc("GetWindowRect")
	procSetWindowPos      = user32.NewProc("SetWindowPos")
	procGetClassNameW     = user32.NewProc("GetClassNameW")
	procGetMonitorInfoW   = user32.NewProc("GetMonitorInfoW")
	procMonitorFromRect   = user32.NewProc("MonitorFromRect")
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

	whCBT          = 5
	hcbtActivate   = 5
	hcbtDestroyWnd = 4
	swpNoSize      = 0x0001
	swpNoZOrder    = 0x0004
	swpNoActivate  = 0x0010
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

// Keeping the position: Windows centres a message box on the screen. A CBT
// hook on the box's thread moves it to where the user last left it when it
// is first activated, and remembers its position when it is destroyed.
var (
	posMu   sync.Mutex
	posFile string               // "" = position mode off
	moved   = map[uintptr]bool{} // boxes already placed (activation repeats)
	cbtHook = syscall.NewCallback(func(code, wparam, lparam uintptr) uintptr {
		switch int32(code) {
		case hcbtActivate:
			placeBox(wparam)
		case hcbtDestroyWnd:
			rememberBox(wparam)
		}
		r, _, _ := procCallNextHookEx.Call(0, code, wparam, lparam)
		return r
	})
)

type rect struct{ left, top, right, bottom int32 }

// isMessageBox: the dialog window itself (class #32770), not its buttons.
func isMessageBox(hwnd uintptr) bool {
	var buf [16]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return n > 0 && syscall.UTF16ToString(buf[:n]) == "#32770"
}

func placeBox(hwnd uintptr) {
	posMu.Lock()
	defer posMu.Unlock()
	if posFile == "" || moved[hwnd] || !isMessageBox(hwnd) {
		return
	}
	moved[hwnd] = true
	data, err := os.ReadFile(posFile)
	if err != nil {
		return
	}
	var x, y int32
	if _, err := fmt.Sscanf(string(data), "%d %d", &x, &y); err != nil {
		return
	}
	var r rect
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return
	}
	w, h := r.right-r.left, r.bottom-r.top
	work, ok := workArea(rect{x, y, x + w, y + h})
	if !ok {
		return // no part on a connected monitor (unplugged): leave the box centred
	}
	x, y = KeepVisible(x, y, w, h, work.left, work.top, work.right, work.bottom)
	_, _, _ = procSetWindowPos.Call(hwnd, 0, uintptr(x), uintptr(y), 0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
}

// workArea: the work area (without taskbar) of the monitor showing most of
// r; false if no part of r is on a connected monitor.
func workArea(r rect) (rect, bool) {
	if procMonitorFromRect.Find() != nil || procGetMonitorInfoW.Find() != nil {
		return rect{}, false
	}
	m, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&r)), 0) // MONITOR_DEFAULTTONULL
	if m == 0 {
		return rect{}, false
	}
	var mi struct {
		cbSize        uint32
		monitor, work rect
		flags         uint32
	}
	mi.cbSize = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := procGetMonitorInfoW.Call(m, uintptr(unsafe.Pointer(&mi))); ok == 0 {
		return rect{}, false
	}
	return mi.work, true
}

func rememberBox(hwnd uintptr) {
	posMu.Lock()
	defer posMu.Unlock()
	if !moved[hwnd] {
		return
	}
	delete(moved, hwnd)
	var r rect
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 || posFile == "" {
		return
	}
	_ = os.WriteFile(posFile, []byte(fmt.Sprintf("%d %d\n", r.left, r.top)), 0o600)
}

// DialogAsk returns an AskFunc that shows a TaskDialog (or a message box).
// With stateDir set, the dialog reopens where it was last closed.
func DialogAsk(stateDir string) (AskFunc, string) {
	if err := procMessageBoxW.Find(); err != nil {
		return nil, "no Windows desktop (" + err.Error() + ")"
	}
	dpiOnce.Do(func() {
		// sharp text with display scaling (per-monitor v2, Windows 10 1703+)
		if procSetDpiAwareness.Find() == nil {
			_, _, _ = procSetDpiAwareness.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4
		}
	})
	posMu.Lock()
	posFile = ""
	if stateDir != "" {
		posFile = filepath.Join(stateDir, "dialog-position")
	}
	posMu.Unlock()
	if os.Getenv("OCBOX_DIALOG") != "messagebox" && taskDialogAvailable() {
		tdTrace("approval dialog: task dialog, %s", Version)
		return taskDialogAsk, ""
	}
	tdTrace("approval dialog: message box, %s", Version)
	return messageBoxAsk, ""
}

// messageBoxAsk: the fallback without comctl32 v6. Yes = allow, No = deny.
// It has no third button: further waiting requests get their own box.
func messageBoxAsk(ctx context.Context, req ApprovalRequest) Answer {
	tdTrace("message box for request %d", req.ID)
	{
		// showInvisible wrote all control characters as escapes, so no NUL either
		title, err1 := syscall.UTF16PtrFromString(dialogTitle(req))
		text, err2 := syscall.UTF16PtrFromString(PlainDialogText(req))
		if err1 != nil || err2 != nil {
			return Deny
		}
		tid := make(chan uintptr, 1)
		answer := make(chan bool, 1)
		go func() {
			// the box belongs to this OS thread; the thread ends with the goroutine
			runtime.LockOSThread()
			id, _, _ := procGetCurrentThreadId.Call()
			tid <- id
			if procSetWindowsHookExW.Find() == nil {
				if hook, _, _ := procSetWindowsHookExW.Call(whCBT, cbtHook, 0, id); hook != 0 {
					defer procUnhookWindowsHook.Call(hook)
				}
			}
			r, _, _ := procMessageBoxW.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)),
				mbYesNo|mbIconQuestion|mbDefButton2|mbSetForeground|mbTopmost)
			answer <- r == idYes
		}()
		id := <-tid
		select {
		case ok := <-answer:
			return allowIf(ok)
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
				return Deny
			case <-tick.C:
			}
		}
	}
}

// DialogInfo describes the approval dialog for `ocbox doctor`.
func DialogInfo(stateDir string) string {
	if _, why := DialogAsk(stateDir); why != "" {
		return "none (" + why + ") – use 'ocbox approvals'"
	}
	kind := "Windows message box"
	if os.Getenv("OCBOX_DIALOG") == "messagebox" {
		kind += " (OCBOX_DIALOG=messagebox)"
	} else if taskDialogAvailable() {
		kind = "Windows task dialog"
	} else if e := taskDialogError(); e != "" {
		kind += " (" + e + ")"
	}
	if stateDir == "" {
		return kind + " (shown by ocbox.exe itself, centred)"
	}
	return kind + " (shown by ocbox.exe itself, reopens at its last position)"
}
