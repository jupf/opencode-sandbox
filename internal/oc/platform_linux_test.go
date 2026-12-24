//go:build linux

package oc

import (
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// The standard folders of ocbox follow XDG_CONFIG_HOME, XDG_DATA_HOME and
// HOME. A file of the project can set them for the terminals of an editor,
// like OCBOX_CONFIG_DIR: a start names the one that puts a folder somewhere
// else than the user account has it.
func TestLoadSettingsNamesAMovedStandardFolder(t *testing.T) {
	account(t, map[string]string{"HOME": "/home/u"})
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	const config, data = "/home/u/.config/opencode-sandbox", "/home/u/.local/share/opencode-sandbox"
	for _, c := range []struct {
		vars         map[string]string
		config, data string
		named        string
	}{
		{map[string]string{"HOME": "/home/u"}, config, data, ""},
		// the places of the account, written out
		{map[string]string{"HOME": "/home/u/", "XDG_CONFIG_HOME": "/home/u/.config/", "XDG_DATA_HOME": "/home/u/.local/share"}, config, data, ""},
		{map[string]string{"HOME": "/home/u", "XDG_CONFIG_HOME": "/p/.cfg"}, "/p/.cfg/opencode-sandbox", data, "XDG_CONFIG_HOME=/p/.cfg"},
		{map[string]string{"HOME": "/home/u", "XDG_DATA_HOME": "/p/.data"}, config, "/p/.data/opencode-sandbox", "XDG_DATA_HOME=/p/.data"},
		// HOME moves both folders and is named once
		{map[string]string{"HOME": "/p/home"}, "/p/home/.config/opencode-sandbox", "/p/home/.local/share/opencode-sandbox", "HOME=/p/home"},
		{map[string]string{"HOME": "/p/home", "XDG_DATA_HOME": "/p/.data"}, "/p/home/.config/opencode-sandbox", "/p/.data/opencode-sandbox",
			"HOME=/p/home, XDG_DATA_HOME=/p/.data"},
		// HOME alone is moved: the folders are where the account has them
		{map[string]string{"HOME": "/p/home", "XDG_CONFIG_HOME": "/home/u/.config", "XDG_DATA_HOME": "/home/u/.local/share"}, config, data, "HOME=/p/home"},
		// OCBOX_CONFIG_DIR wins over XDG_CONFIG_HOME, here back to the place of the account
		{map[string]string{"HOME": "/home/u", "XDG_CONFIG_HOME": "/p/.cfg", "OCBOX_CONFIG_DIR": config}, config, data, ""},
		{map[string]string{"HOME": "/home/u", "XDG_CONFIG_HOME": "/p/.cfg", "OCBOX_CONFIG_DIR": "/q"}, "/q", data, "OCBOX_CONFIG_DIR=/q"},
		// without HOME: the folders of the account, not folders that count
		// from the start folder
		{map[string]string{}, config, data, "HOME="},
		{map[string]string{"HOME": ""}, config, data, "HOME="},
		// a relative folder counts from the start folder
		{map[string]string{"HOME": "/home/u", "XDG_CONFIG_HOME": ".cfg"}, filepath.Join(wd, ".cfg", "opencode-sandbox"), data, "XDG_CONFIG_HOME=.cfg"},
	} {
		s, _, err := LoadSettings(env(c.vars))
		if err != nil {
			t.Fatalf("%v: %v", c.vars, err)
		}
		if s.ConfigDir != c.config || s.DataDir != c.data {
			t.Errorf("%v: folders %q and %q, want %q and %q", c.vars, s.ConfigDir, s.DataDir, c.config, c.data)
		}
		if got := strings.Join(s.FromEnv, ", "); got != c.named {
			t.Errorf("%v: named %q, want %q", c.vars, got, c.named)
		}
	}
}

// XDG_DATA_HOME and HOME move the data folder like OCBOX_DATA_DIR: the
// settings keep the one of the account then. An account without a home
// folder has none, its path would count from the start folder.
func TestLoadSettingsKeepsTheDataFolderBehindXDG(t *testing.T) {
	const data = "/home/u/.local/share/opencode-sandbox"
	for _, c := range []struct {
		account, vars map[string]string
		want          string
	}{
		{map[string]string{"HOME": "/home/u"}, map[string]string{"HOME": "/home/u", "XDG_DATA_HOME": "/p/.data"}, data},
		{map[string]string{"HOME": "/home/u"}, map[string]string{"HOME": "/p/home"}, data},
		{map[string]string{"HOME": "/home/u"}, map[string]string{"XDG_DATA_HOME": "/p/.data"}, data},
		{map[string]string{"HOME": "/home/u"}, map[string]string{"HOME": "/home/u", "XDG_DATA_HOME": "/home/u/.local/share/"}, ""},
		{map[string]string{"HOME": "/home/u"}, map[string]string{"HOME": "/p/home", "OCBOX_DATA_DIR": data}, ""},
		{map[string]string{}, map[string]string{"OCBOX_DATA_DIR": "/q"}, ""},
		{map[string]string{}, map[string]string{}, ""},
	} {
		account(t, c.account)
		s, _, err := LoadSettings(env(c.vars))
		if err != nil {
			t.Fatalf("%v: %v", c.vars, err)
		}
		if s.AccountDataDir != c.want {
			t.Errorf("account %v, environment %v: data folder of the account %q, want %q", c.account, c.vars, s.AccountDataDir, c.want)
		}
	}
}

// What the user account gives comes from the system, not from HOME.
func TestAccountEnvAsksTheSystem(t *testing.T) {
	lookup := accountEnv(env(map[string]string{"HOME": "/elsewhere", "XDG_CONFIG_HOME": "/x", "XDG_DATA_HOME": "/y", "OCBOX_CONFIG_DIR": "/z"}))
	want := "/elsewhere" // an account the system does not know here: HOME counts
	if u, err := user.LookupId(strconv.Itoa(os.Getuid())); err == nil && u.HomeDir != "" {
		want = u.HomeDir
	}
	if got, _ := lookup("HOME"); got != want {
		t.Errorf("HOME of the account = %q, want %q", got, want)
	}
	for _, key := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "OCBOX_CONFIG_DIR"} {
		if v, ok := lookup(key); ok {
			t.Errorf("%s=%q is no part of the account", key, v)
		}
	}
}

func TestPlaceDialog(t *testing.T) {
	// 480×300 dialog on a 1920×1080 screen: keeps 160×100 visible
	for _, tc := range []struct {
		geo    string
		x, y   int
		wx, wy int
		wanted bool
	}{
		{"1920 1080", 700, 450, 700, 450, true},
		{"1920 1080", 1700, 450, 1700, 450, true}, // half out: stays
		{"1920 1080", 1910, 450, 1760, 450, true}, // a few pixels left: pulled in
		{"1920 1080", -470, 450, -320, 450, true}, // left
		{"1920 1080", 700, 1070, 700, 980, true},  // bottom
		{"1920 1080", 2500, 450, 0, 0, false},     // saved on a second monitor that is gone
		{"", 2500, 450, 2500, 450, true},          // unknown display size: trust the saved position
	} {
		x, y, ok := placeDialog(tc.geo, tc.x, tc.y, 480, 300)
		if ok != tc.wanted || ok && (x != tc.wx || y != tc.wy) {
			t.Errorf("placeDialog(%q, %d, %d) = %d, %d, %v", tc.geo, tc.x, tc.y, x, y, ok)
		}
	}
	if geometryValue("WINDOW=1\nX=3\nY=4\nWIDTH=858\nHEIGHT=407\n", "HEIGHT") != 407 {
		t.Error("geometryValue")
	}
}

func TestCheckWorkdir(t *testing.T) {
	home := "/home/u"
	for _, d := range []string{"/", "/home/u", "/home", "/tmp", "/mnt/c", "/home/u/.ssh", "/home/u/.config/x", "/home/u/.aws",
		"/home/u/.azure", "/home/u/.m2", "/home/u/.mozilla/firefox", "/home/u/.password-store", "/home/u/.local/bin",
		"/home/u/.local/share/keyrings", "/home/u/.local/share", "/home/u/.local"} {
		if _, err := CheckWorkdir(d, home); err == nil {
			t.Errorf("%s should be refused", d)
		}
	}
	for _, d := range []string{"/home/u/projects/app", "/home/u/.configuration-tool", "/home/u/.local/share/app", "/home/u/.local/src/app", "/srv/repo"} {
		if _, err := CheckWorkdir(d, home); err != nil {
			t.Errorf("%s should be allowed: %v", d, err)
		}
	}
	if w, err := CheckWorkdir("/mnt/c/Users/u/proj", home); err != nil || w == nil {
		t.Errorf("windows path: want warning, got %q %v", w, err)
	}
	// a Windows drive in WSL: the folders ocbox.exe refuses, in any case
	for _, d := range []string{"/mnt/c/Users", "/mnt/c/Users/me", "/mnt/c/users/ME", "/mnt/c/Users/me/.ssh", "/mnt/c/Users/me/.local/bin/x",
		"/mnt/c/Users/me/AppData", "/mnt/c/Users/me/appdata/Roaming/x", "/mnt/d/Users/me", "/mnt/c/Windows/System32",
		"/mnt/c/Program Files/x", "/mnt/c/Program Files (x86)", "/mnt/c/ProgramData/Docker"} {
		if _, err := CheckWorkdir(d, home); err == nil {
			t.Errorf("%s should be refused", d)
		}
	}
	for _, d := range []string{"/mnt/c/src/repo", "/mnt/d/repo", "/mnt/c/Users/me/source/repos/app", "/mnt/c/Users/me/AppDataTool"} {
		if w, err := CheckWorkdir(d, home); err != nil || w == nil {
			t.Errorf("%s: want warning, got %v %v", d, w, err)
		}
	}
	// a home deeper in the tree: no folder that holds it
	for _, d := range []string{"/data/homes/u", "/data/homes", "/data"} {
		if _, err := CheckWorkdir(d, "/data/homes/u"); err == nil {
			t.Errorf("%s should be refused", d)
		}
	}
	// system directories, and everything below them: /run and /var/run
	// hold docker.sock, mounting it means control over the Docker engine
	for _, d := range []string{"/run", "/run/docker", "/var/run", "/var/run/docker", "/run/user/1000",
		"/proc", "/proc/1/root", "/sys/fs", "/dev", "/dev/shm", "/boot", "/etc/ssl", "/usr/local/src/x",
		"/var/lib/docker/volumes/x", "/mnt/wsl", "/mnt/wslg/runtime-dir", "/lib/x", "/var", "/opt", "/srv"} {
		if _, err := CheckWorkdir(d, home); err == nil {
			t.Errorf("%s should be refused", d)
		}
	}
	for _, d := range []string{"/opt/app", "/srv/repo", "/var/www/site", "/tmp/build", "/mnt/data/proj", "/runner/work", "/devel/x"} {
		if _, err := CheckWorkdir(d, home); err != nil {
			t.Errorf("%s should be allowed: %v", d, err)
		}
	}
}

func TestCheckWorkdirSymlinkedHome(t *testing.T) {
	// $HOME is a symlink (/home/u -> /data/u): ocbox compares the resolved
	// working directory, so the resolved home must count as home too
	real, _ := filepath.EvalSymlinks(t.TempDir())
	link := filepath.Join(t.TempDir(), "home-link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	for _, d := range []string{real, real + "/.ssh", real + "/.config/opencode", filepath.Dir(real)} {
		if _, err := CheckWorkdir(d, link); err == nil {
			t.Errorf("%s should be refused (home %s -> %s)", d, link, real)
		}
	}
	if _, err := CheckWorkdir(real+"/projects/app", link); err != nil {
		t.Errorf("project below the home refused: %v", err)
	}
}

func TestDialogEnv(t *testing.T) {
	for _, tc := range []struct {
		env  []string
		want bool // LC_ALL=C.UTF-8 added
	}{
		{nil, true},
		{[]string{"LANG=C"}, true},
		{[]string{"LANG=de_DE.UTF-8"}, false},
		{[]string{"LANG=en_US.utf8"}, false},
		{[]string{"LC_ALL=C", "LANG=de_DE.UTF-8"}, true},
		{[]string{"LC_ALL=", "LANG=de_DE.UTF-8"}, false},
	} {
		got := DialogEnv(append([]string(nil), tc.env...))
		if added := len(got) > len(tc.env) && got[len(got)-1] == "LC_ALL=C.UTF-8"; added != tc.want {
			t.Errorf("%v: got %v", tc.env, got)
		}
	}
}

// Without the X11 mode nothing keeps the keyboard away from the dialog:
// doctor marks that and says what is missing.
func TestDialogInfoWithoutKeyboardGuard(t *testing.T) {
	if got := dialogInfo(true, true, true, false); got != "zenity (X11, reopens at its last position, answered with the mouse only)" {
		t.Errorf("X11: %q", got)
	}
	for _, c := range []struct {
		xdotool, display, position bool
		want                       string
	}{
		{false, true, true, "needs xdotool: "},
		{true, false, true, "needs an X11 server"},
		{true, true, false, "needs OCBOX_DIALOG_POSITION=1"},
	} {
		got := dialogInfo(c.xdotool, c.display, c.position, false)
		if !strings.Contains(got, "(!)") || !strings.Contains(got, "Tab and Enter allow") || !strings.Contains(got, c.want) {
			t.Errorf("%+v: %q", c, got)
		}
		// wanted that way: no problem
		if got := dialogInfo(c.xdotool, c.display, c.position, true); strings.Contains(got, "(!)") || !strings.Contains(got, "OCBOX_DIALOG_KEYBOARD=1") {
			t.Errorf("%+v with the keyboard switched on: %q", c, got)
		}
	}
}

// The real signals: ocbox survives the one of a closed terminal and the one
// that tells it to end, and removes the session container.
func TestSignalsThatEndASession(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM} {
		f := newFakeDocker(t).add(fakeRule{Prefix: "run ", Exit: 137, Until: "rm -f session"})
		go func() {
			if f.waiting() {
				_ = syscall.Kill(os.Getpid(), sig)
			}
		}()
		code, closed, err := runDocker(f.d.Path, []string{"run", "--name", "session"}, func() { _ = f.d.Quiet("rm", "-f", "session") })
		if err != nil || !closed || code != 128+int(sig) {
			t.Errorf("%v: runDocker = %d, %v, %v, want %d, true, nil", sig, code, closed, err, 128+int(sig))
		}
	}
}
