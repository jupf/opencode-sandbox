package oc

import (
	"regexp"
	"strings"
)

// Windows path handling. Pure functions without a build tag, so the tests run
// on every platform; platform_windows.go wires them in.

var winDrive = regexp.MustCompile(`^([A-Za-z]):(?:[\\/](.*))?$`)

var wslUNC = regexp.MustCompile(`(?i)^[\\/]{2}(?:wsl\$|wsl\.localhost)[\\/]([^\\/]+)(?:[\\/](.*))?$`)

// ParseWSLPath splits a path into a WSL distribution's file system
// (\\wsl.localhost\Ubuntu\home\me\proj or \\wsl$\...) into the distribution
// and the Linux path (/home/me/proj).
func ParseWSLPath(p string) (distro, linux string, ok bool) {
	m := wslUNC.FindStringSubmatch(p)
	if m == nil {
		return "", "", false
	}
	rest := strings.Trim(strings.ReplaceAll(m[2], `\`, "/"), "/")
	return m[1], "/" + rest, true
}

// WSLHostPath is how the docker CLI inside a WSL distribution sees a
// Windows path: C:\x → /mnt/c/x (default automount root), a path in the
// distribution itself → its Linux path.
func WSLHostPath(p string) string {
	if _, linux, ok := ParseWSLPath(p); ok {
		return linux
	}
	if winDrive.MatchString(p) {
		return "/mnt" + WindowsContainerPath(p)
	}
	return p
}

// WindowsContainerPath maps a Windows host path to the path inside the Linux
// container: C:\Users\me\proj → /c/Users/me/proj. The mapping is stable, so
// OpenCode's per-directory sessions find each other again. A folder in a
// WSL distribution keeps its Linux path. Other paths only get forward slashes.
func WindowsContainerPath(p string) string {
	if _, linux, ok := ParseWSLPath(p); ok {
		return linux // same path as with the Linux ocbox in that distribution
	}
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

// WindowsSystemDirs are the system directories from the environment, with
// the standard locations where a variable is missing (a stripped-down
// environment must not turn the protection off).
func WindowsSystemDirs(getenv func(string) string) []string {
	var dirs []string
	for _, v := range []struct{ env, def string }{
		{"SystemRoot", `C:\Windows`},
		{"ProgramFiles", `C:\Program Files`},
		{"ProgramFiles(x86)", `C:\Program Files (x86)`},
		{"ProgramData", `C:\ProgramData`},
	} {
		if d := getenv(v.env); d != "" && !strings.EqualFold(strings.TrimRight(d, `\`), v.def) {
			dirs = append(dirs, d)
		}
		dirs = append(dirs, v.def)
	}
	return dirs
}

// CheckWorkdirWindows is CheckWorkdir for native Windows: it refuses drive
// roots, network/UNC paths, the user profile itself and its parent, the
// folders of homeRefused and AppData in the profile and everything below the
// system directories.
func CheckWorkdirWindows(dir string, d WindowsDirs) error {
	refuse := func() error {
		return neverMounted(dir, "")
	}
	if _, linux, ok := ParseWSLPath(dir); ok {
		// a folder in a WSL distribution: the Linux rules, with the home
		// directory guessed from the path (/home/<user>)
		home := ""
		if parts := strings.SplitN(linux, "/", 4); len(parts) >= 3 && parts[1] == "home" {
			home = "/home/" + parts[2]
		} else if linux == "/root" || strings.HasPrefix(linux, "/root/") {
			home = "/root"
		}
		if _, err := CheckWorkdir(linux, home); err != nil {
			return neverMounted(dir, "no project folder of the WSL distribution")
		}
		return nil
	}
	clean := strings.TrimRight(strings.ReplaceAll(dir, "/", `\`), `\`)
	if strings.HasPrefix(dir, `\\`) || strings.HasPrefix(dir, "//") {
		return neverMounted(dir, "network path").do("use a folder on a local drive or in WSL")
	}
	if m := winDrive.FindStringSubmatch(clean); m == nil || m[2] == "" {
		return refuse() // C:\ (or something that is not an absolute drive path)
	}
	if kind, refused := windowsRefused(clean, d); refused {
		return neverMounted(dir, kind)
	}
	return nil
}

// windowsRefused reports whether a folder on a Windows drive (C:\x, without
// a trailing backslash) is never mounted, and what it is (the kind of
// neverMounted, "" = the profile itself or a folder it is in).
func windowsRefused(clean string, d WindowsDirs) (kind string, refused bool) {
	if d.Home != "" {
		home := strings.TrimRight(d.Home, `\`)
		if strings.EqualFold(clean, home) || hasWinPrefix(home, clean) {
			return "", true
		}
		for _, sub := range append([]string{"AppData"}, homeRefused...) {
			p := home + `\` + strings.ReplaceAll(sub, "/", `\`)
			if strings.EqualFold(clean, p) || hasWinPrefix(clean, p) || hasWinPrefix(p, clean) {
				return homeRefusedKind, true
			}
		}
	}
	for _, s := range d.System {
		s = strings.TrimRight(s, `\`)
		if s != "" && (strings.EqualFold(clean, s) || hasWinPrefix(clean, s)) {
			return "system folder", true
		}
	}
	return "", false
}

// wslDriveDirs reads a path on a Windows drive as WSL shows it
// (/mnt/c/Users/me/x, the default mount point of the drives): the Windows
// path, and the directories windowsRefused protects there. The environment
// of WSL does not name them, so the profile is the folder below Users, and
// the system directories are the standard ones.
func wslDriveDirs(dir string) (string, WindowsDirs) {
	drive, rest, _ := strings.Cut(strings.TrimPrefix(dir, "/mnt/"), "/")
	root := strings.ToUpper(drive) + ":"
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	d := WindowsDirs{System: WindowsSystemDirs(func(string) string { return "" })}
	if strings.EqualFold(parts[0], "Users") {
		user := "user" // /mnt/c/Users itself: the parent of a profile
		if len(parts) > 1 {
			user = parts[1]
		}
		d.Home = root + `\` + parts[0] + `\` + user
	}
	return root + `\` + strings.Join(parts, `\`), d
}

// hasWinPrefix: p is below dir (case-insensitive, at a path separator).
func hasWinPrefix(p, dir string) bool {
	return len(p) > len(dir) && strings.EqualFold(p[:len(dir)], dir) && p[len(dir)] == '\\'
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

// TranslateForWSL rewrites the host paths of a session for the docker CLI
// inside a WSL distribution (see WSLHostPath), including the read-only git
// mounts ("<host>:<container>:ro", the host part has no colon there).
func TranslateForWSL(o *RunOptions) {
	o.HostDir = WSLHostPath(o.HostDir)
	if strings.ContainsAny(o.HomeDir, `/\`) { // not a volume name
		o.HomeDir = WSLHostPath(o.HomeDir)
	}
	o.UserConfig = WSLHostPath(o.UserConfig)
	if o.TokenFile != "" {
		o.TokenFile = WSLHostPath(o.TokenFile)
	}
	if o.EnvFile != "" {
		o.EnvFile = WSLHostPath(o.EnvFile)
	}
	if o.GitConfig != "" {
		o.GitConfig = WSLHostPath(o.GitConfig)
	}
	for i := 1; i < len(o.Protect); i++ {
		if o.Protect[i-1] == "-v" {
			if host, rest, ok := strings.Cut(o.Protect[i], ":"); ok {
				o.Protect[i] = WSLHostPath(host) + ":" + rest
			}
		}
	}
}
