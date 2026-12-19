//go:build windows

package oc

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// Windows part of `ocbox setup` (see setup.go): ocbox.exe goes to
// %LOCALAPPDATA%\Programs\opencode-sandbox, that folder into the user PATH
// (HKCU\Environment), and "Open OpenCode sandbox here" into the Explorer
// context menu of folders and folder backgrounds (HKCU\Software\Classes).
// Registry access goes through the Windows API (advapi32), not reg.exe or
// PowerShell.

const exeName = "ocbox.exe"

const menuLabel = "Open OpenCode sandbox here"

var menuKeys = []string{
	`Software\Classes\Directory\shell\opencode-sandbox`,            // right-click on a folder
	`Software\Classes\Directory\Background\shell\opencode-sandbox`, // right-click inside a folder
}

var (
	advapi32                = syscall.NewLazyDLL("advapi32.dll")
	procRegCreateKeyExW     = advapi32.NewProc("RegCreateKeyExW")
	procRegSetValueExW      = advapi32.NewProc("RegSetValueExW")
	procRegDeleteTreeW      = advapi32.NewProc("RegDeleteTreeW")
	procSendMessageTimeoutW = user32.NewProc("SendMessageTimeoutW")
)

func installDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base, _ = os.UserCacheDir()
	}
	return filepath.Join(base, "Programs", "opencode-sandbox")
}

func (a *App) setupPlatform(dir, exe string) error {
	added, err := userPathAdd(dir)
	if err != nil {
		return fmt.Errorf("adding to PATH: %w", err)
	}
	if added {
		a.tell(note("added to your PATH").at(dir).do("open a new terminal to use 'ocbox'"))
	}
	for _, k := range menuKeys {
		if err := regSetString(k, "", menuLabel); err != nil {
			return fmt.Errorf("context menu: %w", err)
		}
		if err := regSetString(k+`\command`, "", `"`+exe+`" open "%V"`); err != nil {
			return fmt.Errorf("context menu: %w", err)
		}
	}
	a.tell(note("Explorer menu added: right-click a folder → %q", menuLabel).at("Windows 11: under \"Show more options\""))
	return nil
}

// completionHint is what the user has to do for tab completion: ocbox does
// not touch the PowerShell profile.
func completionHint() string {
	return "Tab completion in PowerShell: put this line into your profile (notepad $PROFILE):\n" +
		"  ocbox completion powershell | Out-String | Invoke-Expression\n" +
		"Then open a new terminal.\n"
}

// uninstallPlatform removes the context menu and the PATH entry. ocbox.exe
// itself stays (a running program cannot delete itself on Windows).
func (a *App) uninstallPlatform() error {
	for _, k := range menuKeys {
		if err := regDeleteTree(k); err != nil {
			return fmt.Errorf("context menu: %w", err)
		}
	}
	a.info("removed the Explorer context menu")
	dir := installDir()
	if removed, err := userPathRemove(dir); err != nil {
		return fmt.Errorf("PATH: %w", err)
	} else if removed {
		a.info("removed %s from your PATH", dir)
	}
	return nil
}

// dialogHints: the Windows dialog needs nothing extra.
func dialogHints() []*Message { return nil }

func userPathAdd(dir string) (bool, error) {
	return userPathEdit(func(cur string) (string, bool) { return PathListAdd(cur, dir) })
}

func userPathRemove(dir string) (bool, error) {
	return userPathEdit(func(cur string) (string, bool) { return PathListRemove(cur, dir) })
}

// userPathEdit changes the user PATH (HKCU\Environment\Path) and tells
// Explorer about it, so new terminals see the change.
func userPathEdit(edit func(string) (string, bool)) (bool, error) {
	h, err := regCreate(`Environment`)
	if err != nil {
		return false, err
	}
	defer syscall.RegCloseKey(h)
	cur, typ, err := regGetString(h, "Path")
	if err != nil && !errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
		return false, err
	}
	if typ != syscall.REG_SZ {
		typ = syscall.REG_EXPAND_SZ // the default type of the user PATH
	}
	next, changed := edit(cur)
	if !changed {
		return false, nil
	}
	if err := regSetValue(h, "Path", next, typ); err != nil {
		return false, err
	}
	env, _ := syscall.UTF16PtrFromString("Environment")
	var result uintptr
	// HWND_BROADCAST, WM_SETTINGCHANGE, SMTO_ABORTIFHUNG, 5 s
	_, _, _ = procSendMessageTimeoutW.Call(0xffff, 0x001A, 0, uintptr(unsafe.Pointer(env)), 0x0002, 5000,
		uintptr(unsafe.Pointer(&result)))
	return true, nil
}

// Registry helpers (HKEY_CURRENT_USER only) ------------------------------------

func regCreate(path string) (syscall.Handle, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var h syscall.Handle
	r, _, _ := procRegCreateKeyExW.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(p)), 0, 0, 0,
		uintptr(syscall.KEY_READ|syscall.KEY_WRITE), 0, uintptr(unsafe.Pointer(&h)), 0)
	if r != 0 {
		return 0, syscall.Errno(r)
	}
	return h, nil
}

// regSetString sets a REG_SZ value of key path ("" = the default value).
func regSetString(path, name, value string) error {
	h, err := regCreate(path)
	if err != nil {
		return err
	}
	defer syscall.RegCloseKey(h)
	return regSetValue(h, name, value, syscall.REG_SZ)
}

func regSetValue(h syscall.Handle, name, value string, typ uint32) error {
	var np *uint16 // nil = the key's default value
	if name != "" {
		var err error
		if np, err = syscall.UTF16PtrFromString(name); err != nil {
			return err
		}
	}
	data, err := syscall.UTF16FromString(value)
	if err != nil {
		return err
	}
	r, _, _ := procRegSetValueExW.Call(uintptr(h), uintptr(unsafe.Pointer(np)), 0, uintptr(typ),
		uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)*2))
	if r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

func regGetString(h syscall.Handle, name string) (string, uint32, error) {
	np, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return "", 0, err
	}
	var typ, n uint32
	if err := syscall.RegQueryValueEx(h, np, nil, &typ, nil, &n); err != nil {
		return "", 0, err
	}
	if n < 2 {
		return "", typ, nil
	}
	buf := make([]uint16, n/2+1)
	if err := syscall.RegQueryValueEx(h, np, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &n); err != nil {
		return "", 0, err
	}
	return syscall.UTF16ToString(buf), typ, nil
}

func regDeleteTree(path string) error {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	r, _, _ := procRegDeleteTreeW.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(p)))
	if r != 0 && syscall.Errno(r) != syscall.ERROR_FILE_NOT_FOUND {
		return syscall.Errno(r)
	}
	return nil
}
