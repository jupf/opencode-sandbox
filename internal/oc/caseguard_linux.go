//go:build linux

package oc

import (
	"strings"
	"syscall"
)

// In WSL a Windows drive (/mnt/c) offers NTFS' per-directory case
// sensitivity as an extended attribute. Other Linux file systems do not have
// it and are case-sensitive (one that is not is noticed by caseAlias).
const wslCaseXattr = "system.wsl_case_sensitive"

const caseUndoHint = "Undo: setfattr -n system.wsl_case_sensitive -v 0 <folder>"

func platformCaseSensitive(dir string) (bool, error) {
	buf := make([]byte, 8)
	n, err := syscall.Getxattr(dir, wslCaseXattr, buf)
	if err != nil {
		return true, nil
	}
	return strings.TrimSpace(string(buf[:n])) != "0", nil
}

func platformSetCaseSensitive(dir string) error {
	return syscall.Setxattr(dir, wslCaseXattr, []byte("1"), 0)
}

// Windows cannot be asked from here; shortNames tries the usual names.
func platformShortName(string) string { return "" }
