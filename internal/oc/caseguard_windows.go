//go:build windows

package oc

import (
	"errors"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// Per-directory case sensitivity of NTFS (Windows 10 1803 and later), the
// same flag as `fsutil file setCaseSensitiveInfo <dir> enable`. Set through
// the Windows API by ocbox.exe itself: no helper process.

var (
	procGetFileInformationByHandleEx = kernel32.NewProc("GetFileInformationByHandleEx")
	procSetFileInformationByHandle   = kernel32.NewProc("SetFileInformationByHandle")
)

const (
	fileCaseSensitiveInfo      = 23  // FILE_INFO_BY_HANDLE_CLASS
	fileCSFlagCaseSensitiveDir = 0x1 // FILE_CASE_SENSITIVE_INFO.Flags
	fileReadAttributes         = 0x80
	fileWriteAttributes        = 0x100
)

const caseUndoHint = "Undo: fsutil file setCaseSensitiveInfo <folder> disable"

// longPath lets the Windows API take paths of more than 260 characters.
func longPath(p string) string {
	if len(p) < 240 || strings.HasPrefix(p, `\\`) || !filepath.IsAbs(p) {
		return p
	}
	return `\\?\` + p
}

func openDirHandle(dir string, access uint32) (syscall.Handle, error) {
	p, err := syscall.UTF16PtrFromString(longPath(dir))
	if err != nil {
		return syscall.InvalidHandle, err
	}
	return syscall.CreateFile(p, access,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING,
		syscall.FILE_FLAG_BACKUP_SEMANTICS|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
}

func platformCaseSensitive(dir string) (bool, error) {
	h, err := openDirHandle(dir, fileReadAttributes)
	if err != nil {
		return false, err
	}
	defer syscall.CloseHandle(h)
	var flags uint32
	r, _, e := procGetFileInformationByHandleEx.Call(uintptr(h), fileCaseSensitiveInfo,
		uintptr(unsafe.Pointer(&flags)), unsafe.Sizeof(flags))
	if r == 0 {
		return false, caseErr(e)
	}
	return flags&fileCSFlagCaseSensitiveDir != 0, nil
}

func platformSetCaseSensitive(dir string) error {
	h, err := openDirHandle(dir, fileWriteAttributes)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	flags := uint32(fileCSFlagCaseSensitiveDir)
	r, _, e := procSetFileInformationByHandle.Call(uintptr(h), fileCaseSensitiveInfo,
		uintptr(unsafe.Pointer(&flags)), unsafe.Sizeof(flags))
	if r == 0 {
		return caseErr(e)
	}
	return nil
}

// caseErr puts Windows' terse answers into words.
func caseErr(e error) error {
	if errors.Is(e, syscall.Errno(145)) { // ERROR_DIR_NOT_EMPTY
		return errors.New("Windows makes only an empty folder case-sensitive")
	}
	return note("Windows did not make the folder case-sensitive").
		at(e.Error(), "needs an NTFS drive and the Windows feature 'Windows Subsystem for Linux'")
}

// platformShortName asks Windows for the 8.3 short name of p ("" if none).
func platformShortName(p string) string {
	ptr, err := syscall.UTF16PtrFromString(longPath(p))
	if err != nil {
		return ""
	}
	var data syscall.Win32finddata
	h, err := syscall.FindFirstFile(ptr, &data)
	if err != nil {
		return ""
	}
	syscall.FindClose(h)
	return syscall.UTF16ToString(data.AlternateFileName[:])
}
