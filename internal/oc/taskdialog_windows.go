//go:build windows

package oc

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// The approval question as a TaskDialog (comctl32 v6): the main instruction
// in large type names request type and project, the content lists the
// values, the footer the waiting requests. Buttons "Allow" and "Deny" (and
// "Allow all N" when more fetches of the session wait), Deny is the default; Esc and the close button deny too. Hyperlinks stay off,
// so nothing from the sandbox becomes clickable.
//
// TaskDialogIndirect is only in comctl32 version 6, which Windows loads for
// programs whose manifest asks for it. ocbox.exe has no manifest (no resource
// compiler, standard library only), so the dialog thread activates an
// activation context from a small manifest file instead (CreateActCtxW),
// and loads comctl32 inside it.

var (
	kernel32tc           = syscall.NewLazyDLL("kernel32.dll")
	procCreateActCtxW    = kernel32tc.NewProc("CreateActCtxW")
	procActivateActCtx   = kernel32tc.NewProc("ActivateActCtx")
	procDeactivateActCt  = kernel32tc.NewProc("DeactivateActCtx")
	procSetForeground    = user32.NewProc("SetForegroundWindow")
	procSendMessageW     = user32.NewProc("SendMessageW")
	procIsWindowVisible  = user32.NewProc("IsWindowVisible")
	procGetAsyncKeyState = user32.NewProc("GetAsyncKeyState")
	procGetCursorPos     = user32.NewProc("GetCursorPos")
	procSetFocus         = user32.NewProc("SetFocus")
)

// keyboardClick reports whether a button click of the dialog hwnd came from
// the keyboard: Enter, Esc, Space or F4 (Alt+F4) is down, or the mouse
// pointer is not over the dialog. A click with the mouse has the pointer on
// a button and none of these keys down.
func keyboardClick(hwnd uintptr) bool {
	for _, vk := range []uintptr{0x0D, 0x1B, 0x20, 0x73} { // VK_RETURN, VK_ESCAPE, VK_SPACE, VK_F4
		if state, _, _ := procGetAsyncKeyState.Call(vk); state&0x8000 != 0 {
			return true
		}
	}
	var pt struct{ x, y int32 }
	var r rect
	ok1, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	ok2, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	if ok1 == 0 || ok2 == 0 {
		return false // cannot tell: do not lock the user out of the dialog
	}
	return pt.x < r.left || pt.x >= r.right || pt.y < r.top || pt.y >= r.bottom
}

const comctl6Manifest = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <dependency>
    <dependentAssembly>
      <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0"
        processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
    </dependentAssembly>
  </dependency>
</assembly>
`

const (
	tdfAllowDialogCancellation = 0x0008
	tdfCallbackTimer           = 0x0800
	tdfSizeToContent           = 0x01000000

	tdnCreated       = 0
	tdnButtonClicked = 2
	tdnTimer         = 4
	tdnDestroyed     = 5

	tdmClickButton = 0x0400 + 102 // WM_USER + 102

	// MAKEINTRESOURCEW(-3) / (-4): the value is cut to a WORD first, so
	// the pointer is 0xFFFD / 0xFFFC. A sign-extended -3 is not an integer
	// resource for comctl32 but a string pointer, and it crashes.
	tdInformationIcon uintptr = 0xFFFD
	tdShieldIcon      uintptr = 0xFFFC

	idAllow    = 100
	idDeny     = 101
	idAllowAll = 102
	idCancel   = 2

	hwndTopmost = ^uintptr(0) // (HWND)-1

	// TASKDIALOGCONFIG is declared with #pragma pack(1): on 64-bit Windows
	// the pointers are not 8-byte aligned. It is laid out by hand.
	tdcSize = 160
)

var (
	tdOnce     sync.Once
	tdActCtx   uintptr
	tdIndirect uintptr  // TaskDialogIndirect, 0 = not available
	tdDialogs  sync.Map // callback data (dialog number) -> *tdState
	tdNext     atomic.Uint64
	// tdFailed: TaskDialogIndirect returned an error once; from then on the
	// message box is used and `ocbox doctor` shows the error.
	tdFailed   atomic.Value // string
	tdCallback = syscall.NewCallback(func(hwnd, msg, wparam, lparam, data uintptr) uintptr {
		if msg != tdnTimer {
			var r rect
			_, _, _ = procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
			vis, _, _ := procIsWindowVisible.Call(hwnd)
			tdTrace("task dialog notification %d (wparam %d): hwnd %#x visible %d rect %v", msg, wparam, hwnd, vis, r)
		}
		switch msg {
		case tdnCreated:
			_, _, _ = procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoSize|0x0002|swpNoActivate) // SWP_NOMOVE
			placeBox(hwnd)
			_, _, _ = procSetForeground.Call(hwnd)
			if st, ok := tdDialogs.Load(data); ok && !st.(*tdState).keyboard {
				// no button has the focus: Space has nothing to press
				_, _, _ = procSetFocus.Call(0)
			}
		case tdnButtonClicked:
			st, ok := tdDialogs.Load(data)
			if ok && !st.(*tdState).keyboard && !st.(*tdState).withdrawn.Load() && keyboardClick(hwnd) {
				// Enter or Esc typed for the terminal behind the dialog
				// must not answer it: the dialog stays open
				tdTrace("button %d from the keyboard ignored (OCBOX_DIALOG_KEYBOARD=1 allows it)", wparam)
				return 1 // S_FALSE
			}
			// the button, from the notification itself: the pnButton
			// result of TaskDialogIndirect came back 0 on Windows 11
			if ok {
				st.(*tdState).clicked.Store(int32(wparam))
			}
		case tdnTimer:
			if st, ok := tdDialogs.Load(data); ok {
				if st.(*tdState).withdrawn.Load() {
					_, _, _ = procSendMessageW.Call(hwnd, tdmClickButton, idDeny, 0)
				} else if !st.(*tdState).keyboard && wparam < 1000 {
					// the dialog manager sets the focus after TDN_CREATED;
					// not while a mouse button is down (a click in progress)
					if down, _, _ := procGetAsyncKeyState.Call(0x01); down&0x8000 == 0 { // VK_LBUTTON
						_, _, _ = procSetFocus.Call(0)
					}
				}
			}
		case tdnDestroyed:
			rememberBox(hwnd)
		}
		return 0 // S_OK
	})
)

// tdState is what the callback knows about one dialog.
type tdState struct {
	keyboard  bool         // OCBOX_DIALOG_KEYBOARD=1: Enter, Space and Esc answer
	withdrawn atomic.Bool  // the fetcher withdrew the question: press Deny
	clicked   atomic.Int32 // button from TDN_BUTTON_CLICKED
}

// actCtx is ACTCTXW (natural alignment).
type actCtx struct {
	cbSize                 uint32
	dwFlags                uint32
	lpSource               *uint16
	wProcessorArchitecture uint16
	wLangID                uint16
	lpAssemblyDirectory    *uint16
	lpResourceName         *uint16
	lpApplicationName      *uint16
	hModule                uintptr
}

// taskDialogAvailable loads comctl32 v6 once and reports whether
// TaskDialogIndirect is there (Windows Vista and later, 64-bit ocbox.exe).
func taskDialogAvailable() bool {
	tdOnce.Do(func() {
		if unsafe.Sizeof(uintptr(0)) != 8 || procCreateActCtxW.Find() != nil {
			return
		}
		dir, err := os.UserCacheDir()
		if err != nil {
			dir = os.TempDir()
		}
		manifest := filepath.Join(dir, "opencode-sandbox", "comctl6.manifest")
		if data, err := os.ReadFile(manifest); err != nil || string(data) != comctl6Manifest {
			_ = os.MkdirAll(filepath.Dir(manifest), 0o755)
			if os.WriteFile(manifest, []byte(comctl6Manifest), 0o644) != nil {
				return
			}
		}
		src, err := syscall.UTF16PtrFromString(manifest)
		if err != nil {
			return
		}
		ac := actCtx{lpSource: src}
		ac.cbSize = uint32(unsafe.Sizeof(ac))
		h, _, _ := procCreateActCtxW.Call(uintptr(unsafe.Pointer(&ac)))
		if h == 0 || h == ^uintptr(0) { // INVALID_HANDLE_VALUE
			return
		}
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		var cookie uintptr
		if ok, _, _ := procActivateActCtx.Call(h, uintptr(unsafe.Pointer(&cookie))); ok == 0 {
			return
		}
		defer procDeactivateActCt.Call(0, cookie)
		mod, err := syscall.LoadLibrary("comctl32.dll")
		if err != nil {
			return
		}
		proc, err := syscall.GetProcAddress(mod, "TaskDialogIndirect")
		if err != nil {
			return
		}
		// register the v6 window classes for this process
		if icc, err := syscall.GetProcAddress(mod, "InitCommonControlsEx"); err == nil {
			init := [2]uint32{8, 0x0000FFFF} // INITCOMMONCONTROLSEX: dwSize, all ICC_* classes
			_, _, _ = syscall.SyscallN(icc, uintptr(unsafe.Pointer(&init[0])))
		}
		tdActCtx, tdIndirect = h, proc
	})
	tdTrace("task dialog: actctx %#x, TaskDialogIndirect %#x", tdActCtx, tdIndirect)
	return tdIndirect != 0 && tdFailed.Load() == nil
}

// taskDialogError is the error of the last failed TaskDialog, or "".
func taskDialogError() string {
	if e, ok := tdFailed.Load().(string); ok {
		return e
	}
	return ""
}

// tdConfig fills a TASKDIALOGCONFIG (pack 1, 64-bit offsets).
type tdConfig [tdcSize]byte

func (c *tdConfig) u32(off int, v uint32)  { binary.LittleEndian.PutUint32(c[off:], v) }
func (c *tdConfig) ptr(off int, v uintptr) { binary.LittleEndian.PutUint64(c[off:], uint64(v)) }

func taskDialogAsk(ctx context.Context, req ApprovalRequest) Answer {
	tdTrace("request %d (%s, project %q, url %d chars, query %d chars, waiting %d/%d)",
		req.ID, req.Kind, req.Project, len(req.URL), len(req.Query), req.WaitingSame, req.WaitingOther)
	instruction, content, footer := TaskDialogText(req)
	strs := make([]*uint16, 0, 6)
	u := func(s string) uintptr {
		p, err := syscall.UTF16PtrFromString(s) // stripInvisible removed NULs
		if err != nil {
			p, _ = syscall.UTF16PtrFromString("?")
		}
		strs = append(strs, p)
		return uintptr(unsafe.Pointer(p))
	}
	title, ins, cont, foot := u(dialogTitle(req)), u(instruction), u(content), u(footer)
	// TASKDIALOG_BUTTON {int id; PCWSTR text} packed: 12 bytes each
	var buttons [36]byte
	binary.LittleEndian.PutUint32(buttons[0:], idAllow)
	binary.LittleEndian.PutUint64(buttons[4:], uint64(u("Allow")))
	binary.LittleEndian.PutUint32(buttons[12:], idDeny)
	binary.LittleEndian.PutUint64(buttons[16:], uint64(u("Deny")))
	nButtons := uint32(2)
	if len(req.Also) > 0 {
		// last, like the extra button of zenity
		binary.LittleEndian.PutUint32(buttons[24:], idAllowAll)
		binary.LittleEndian.PutUint64(buttons[28:], uint64(u(allowAllLabel(req))))
		nButtons = 3
	}

	icon := tdInformationIcon
	if req.IsSearch() {
		icon = tdShieldIcon
	}
	id := uintptr(tdNext.Add(1))
	st := &tdState{keyboard: dialogKeyboard.Load()}
	tdDialogs.Store(id, st)
	defer tdDialogs.Delete(id)

	var c tdConfig
	c.u32(0, tdcSize)                                                       // cbSize
	c.u32(20, tdfAllowDialogCancellation|tdfCallbackTimer|tdfSizeToContent) // dwFlags
	c.ptr(28, title)                                                        // pszWindowTitle
	c.ptr(36, icon)                                                         // pszMainIcon
	c.ptr(44, ins)                                                          // pszMainInstruction
	c.ptr(52, cont)                                                         // pszContent
	c.u32(60, nButtons)                                                     // cButtons
	c.ptr(64, uintptr(unsafe.Pointer(&buttons[0])))                         // pButtons
	c.u32(72, idDeny)                                                       // nDefaultButton
	c.ptr(132, foot)                                                        // pszFooter
	c.ptr(140, tdCallback)                                                  // pfCallback
	c.ptr(148, id)                                                          // lpCallbackData

	answer := make(chan Answer, 1)
	failed := make(chan bool, 1)
	go func() {
		runtime.LockOSThread() // the dialog belongs to this thread; it ends with the goroutine
		var cookie uintptr
		if ok, _, _ := procActivateActCtx.Call(tdActCtx, uintptr(unsafe.Pointer(&cookie))); ok != 0 {
			defer procDeactivateActCt.Call(0, cookie)
		}
		var pressed int32
		tdTrace("calling TaskDialogIndirect")
		hr, _, _ := syscall.SyscallN(tdIndirect, uintptr(unsafe.Pointer(&c[0])), uintptr(unsafe.Pointer(&pressed)), 0, 0)
		runtime.KeepAlive(strs)
		runtime.KeepAlive(&buttons)
		tdTrace("TaskDialogIndirect returned HRESULT 0x%08X, button %d", uint32(hr), pressed)
		if hr != 0 {
			tdFailed.Store(fmt.Sprintf("TaskDialogIndirect failed: HRESULT 0x%08X", uint32(hr)))
			failed <- true
			return
		}
		clicked := st.clicked.Load()
		tdTrace("clicked button %d", clicked)
		switch {
		case clicked == idAllow && (pressed == 0 || pressed == idAllow):
			answer <- Allow
		case clicked == idAllowAll && nButtons == 3 && (pressed == 0 || pressed == idAllowAll):
			answer <- AllowAll
		default:
			answer <- Deny
		}
	}()
	select {
	case ok := <-answer:
		return ok
	case <-failed:
		// no dialog came up: ask with the message box instead of denying
		return messageBoxAsk(ctx, req)
	case <-ctx.Done():
		// withdrawn by the fetcher: the dialog's timer (every ~200 ms)
		// presses "Deny"
		st.withdrawn.Store(true)
		select {
		case <-answer:
		case <-failed:
		}
		return Deny
	}
}

// Trace lines go to dialogTrace (ocbox approvals test) and to dialog.log in
// the user cache dir, so a dialog that never shows can be looked into
// after a session. The file is kept small.
var traceMu sync.Mutex

func init() { bridgeTrace = tdTrace }

func tdTrace(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if dialogTrace != nil {
		dialogTrace("%s", msg)
	}
	traceMu.Lock()
	defer traceMu.Unlock()
	dir, err := os.UserCacheDir()
	if err != nil {
		return
	}
	p := filepath.Join(dir, "opencode-sandbox", "dialog.log")
	if fi, err := os.Stat(p); err == nil && fi.Size() > 256*1024 {
		_ = os.Remove(p)
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s pid %d  %s\n", time.Now().Format("2006-01-02 15:04:05.000"), os.Getpid(), msg)
}
