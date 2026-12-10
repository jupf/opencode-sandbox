package oc

import (
	"fmt"
	"regexp"
	"strings"
)

// Windows path handling. Pure functions without a build tag, so the tests run
// on every platform; platform_windows.go wires them in.

var winDrive = regexp.MustCompile(`^([A-Za-z]):(?:[\\/](.*))?$`)

// WindowsContainerPath maps a Windows host path to the path inside the Linux
// container: C:\Users\me\proj → /c/Users/me/proj. The mapping is stable, so
// OpenCode's per-directory sessions find each other again. Other paths only
// get forward slashes.
func WindowsContainerPath(p string) string {
	if m := winDrive.FindStringSubmatch(p); m != nil {
		rest := strings.TrimRight(strings.ReplaceAll(m[2], `\`, "/"), "/")
		if rest == "" {
			return "/" + strings.ToLower(m[1])
		}
		return "/" + strings.ToLower(m[1]) + "/" + rest
	}
	return strings.ReplaceAll(p, `\`, "/")
}

// WindowsDirs are the directories CheckWorkdirWindows protects, normally from
// the environment (USERPROFILE, SystemRoot, ProgramFiles, ...).
type WindowsDirs struct {
	Home   string   // %USERPROFILE%
	System []string // %SystemRoot%, %ProgramFiles%, %ProgramFiles(x86)%, %ProgramData%
}

// CheckWorkdirWindows is CheckWorkdir for native Windows: it refuses drive
// roots, network/UNC paths, the user profile itself and its parent, secrets
// folders in the profile and everything below the system directories.
func CheckWorkdirWindows(dir string, d WindowsDirs) error {
	refuse := func() error {
		return fmt.Errorf("refusing to mount '%s' – cd into a project directory first", dir)
	}
	clean := strings.TrimRight(strings.ReplaceAll(dir, "/", `\`), `\`)
	if strings.HasPrefix(dir, `\\`) || strings.HasPrefix(dir, "//") {
		return fmt.Errorf("refusing to mount '%s' – network and \\\\wsl.localhost paths are not supported, use a folder on a local drive", dir)
	}
	if m := winDrive.FindStringSubmatch(clean); m == nil || m[2] == "" {
		return refuse() // C:\ (or something that is not an absolute drive path)
	}
	if d.Home != "" {
		home := strings.TrimRight(d.Home, `\`)
		if strings.EqualFold(clean, home) || strings.EqualFold(clean, parentWin(home)) {
			return refuse()
		}
		for _, sub := range []string{".ssh", ".config", ".gnupg", ".docker", ".kube", ".aws", "AppData"} {
			p := home + `\` + sub
			if strings.EqualFold(clean, p) || hasWinPrefix(clean, p) {
				return fmt.Errorf("refusing to mount '%s'", dir)
			}
		}
	}
	for _, s := range d.System {
		s = strings.TrimRight(s, `\`)
		if s != "" && (strings.EqualFold(clean, s) || hasWinPrefix(clean, s)) {
			return fmt.Errorf("refusing to mount '%s' (system directory)", dir)
		}
	}
	return nil
}

// hasWinPrefix: p is below dir (case-insensitive, at a path separator).
func hasWinPrefix(p, dir string) bool {
	return len(p) > len(dir) && strings.EqualFold(p[:len(dir)], dir) && p[len(dir)] == '\\'
}

func parentWin(p string) string {
	if i := strings.LastIndex(p, `\`); i > 0 {
		return p[:i]
	}
	return p
}

// PathListAdd appends dir to a Windows PATH value (";"-separated) unless it
// is already there (case-insensitive, trailing backslash ignored).
func PathListAdd(list, dir string) (string, bool) {
	for _, e := range strings.Split(list, ";") {
		if samePathEntry(e, dir) {
			return list, false
		}
	}
	if list == "" || strings.HasSuffix(list, ";") {
		return list + dir, true
	}
	return list + ";" + dir, true
}

// PathListRemove removes every entry equal to dir from a Windows PATH value.
func PathListRemove(list, dir string) (string, bool) {
	var keep []string
	removed := false
	for _, e := range strings.Split(list, ";") {
		if samePathEntry(e, dir) {
			removed = true
			continue
		}
		keep = append(keep, e)
	}
	if !removed {
		return list, false
	}
	return strings.Join(keep, ";"), true
}

func samePathEntry(a, b string) bool {
	norm := func(s string) string { return strings.TrimRight(strings.TrimSpace(s), `\`) }
	return norm(a) != "" && strings.EqualFold(norm(a), norm(b))
}
