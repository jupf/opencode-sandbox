//go:build !windows

package oc

import (
	"fmt"
	"os"
	"path/filepath"
)

// Sizes of the sandbox homes where they are directories. On Windows they
// are docker volumes, and Docker is asked instead (platform_windows.go).

// humanSize prints a byte count like du -h does.
func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGT"[exp])
}

// dirHomeSizes adds up the files of each home directory (symlinks are not
// followed: the sandbox writes these directories).
func dirHomeSizes(dataDir string, homes []HomeEntry) map[string]string {
	sizes := map[string]string{}
	for _, h := range homes {
		var n int64
		_ = filepath.WalkDir(filepath.Join(dataDir, "homes", h.Key), func(_ string, e os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() {
				n += fi.Size()
			}
			return nil
		})
		sizes[h.Key] = humanSize(n)
	}
	return sizes
}
