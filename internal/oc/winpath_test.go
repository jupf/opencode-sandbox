package oc

import (
	"reflect"
	"strings"
	"testing"
)

func TestWindowsContainerPath(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Users\me\proj`:                    "/c/Users/me/proj",
		`d:\src\app\`:                         "/d/src/app",
		`C:/Users/me/x y`:                     "/c/Users/me/x y",
		`C:\`:                                 "/c",
		`/home/u/app`:                         "/home/u/app",
		`\\server\share\x`:                    "//server/share/x",
		`\\wsl.localhost\Ubuntu\home\me\proj`: "/home/me/proj",
		`\\wsl$\Debian\srv\app\`:              "/srv/app",
		`relative\path\too`:                   "relative/path/too",
	} {
		if got := WindowsContainerPath(in); got != want {
			t.Errorf("WindowsContainerPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckWorkdirWindows(t *testing.T) {
	d := WindowsDirs{Home: `C:\Users\me`, System: []string{`C:\Windows`, `C:\Program Files`, `C:\Program Files (x86)`, `C:\ProgramData`, ""}}
	for _, dir := range []string{
		`C:\`, `c:`, `D:\`, `C:\Users`, `C:\Users\me`, `c:\users\ME\`, `C:\Users\me\.ssh`, `C:\Users\me\AppData\Roaming\x`,
		`C:\Windows`, `C:\Windows\System32`, `c:\program files\Git`, `C:\ProgramData\Docker`,
		`\\server\share\proj`, `//server/share`, `relative`,
		`\\wsl.localhost\Ubuntu`, `\\wsl.localhost\Ubuntu\home\me`, `\\wsl$\Ubuntu\home\me\.ssh`, `\\wsl.localhost\Ubuntu\mnt\c`,
		`\\wsl.localhost\Ubuntu\root`, `\\wsl.localhost\Ubuntu\etc`, `\\wsl.localhost\Ubuntu\home`,
		`\\wsl.localhost\Ubuntu\mnt\c\Users\me`, `\\wsl.localhost\Ubuntu\mnt\c\Users\me\.ssh`,
		`C:\Users\me\.azure`, `C:\Users\me\.m2\x`, `C:\Users\me\.local\bin`, `C:\Users\me\.local`, `C:\Users\me\.mozilla`,
	} {
		if err := CheckWorkdirWindows(dir, d); err == nil {
			t.Errorf("%s should be refused", dir)
		}
	}
	for _, dir := range []string{
		`\\wsl.localhost\Ubuntu\home\me\proj`, `\\WSL$\Ubuntu\srv\repo`,
		`C:\Users\me\projects\app`, `C:\Users\me\.configuration-tool`, `C:\Users\me\.local\src\app`, `D:\src\repo`, `C:\Users\me\AppDataTool`, `C:\Windows.old.projects`,
	} {
		if err := CheckWorkdirWindows(dir, d); err != nil {
			t.Errorf("%s should be allowed: %v", dir, err)
		}
	}
}

func TestPathList(t *testing.T) {
	dir := `C:\Users\me\AppData\Local\Programs\opencode-sandbox`
	got, changed := PathListAdd(`C:\a;%USERPROFILE%\bin`, dir)
	if !changed || got != `C:\a;%USERPROFILE%\bin;`+dir {
		t.Errorf("add: %q %v", got, changed)
	}
	if again, changed := PathListAdd(got, strings.ToUpper(dir)+`\`); changed || again != got {
		t.Errorf("add twice: %q %v", again, changed)
	}
	if got, _ := PathListAdd("", dir); got != dir {
		t.Errorf("add to empty: %q", got)
	}
	if got, _ := PathListAdd(`C:\a;`, dir); got != `C:\a;`+dir {
		t.Errorf("add after trailing ';': %q", got)
	}
	back, changed := PathListRemove(`C:\a;`+dir+`\;%USERPROFILE%\bin`, dir)
	if !changed || back != `C:\a;%USERPROFILE%\bin` {
		t.Errorf("remove: %q %v", back, changed)
	}
	if _, changed := PathListRemove(`C:\a`, dir); changed {
		t.Error("remove of a missing entry must not change anything")
	}
}

func TestPlainDialogText(t *testing.T) {
	txt := PlainDialogText(ApprovalRequest{Kind: "fetch", Host: "evil.example", URL: "https://evil.example/\u202egpj.exe\x00\x1b[2J", Project: `C:\Users\me\proj`})
	for _, bad := range []string{"\u202e", "\x00", "\x1b"} {
		if strings.Contains(txt, bad) {
			t.Errorf("text contains %q: %q", bad, txt)
		}
	}
	for _, want := range []string{"READ A WEB PAGE?", "from proj", `C:\Users\me\proj`, `https://evil.example/\u202egpj.exe\x00\x1b[2J`, "Allow = Yes / Ja,  Deny = No / Nein"} {
		if !strings.Contains(txt, want) {
			t.Errorf("missing %q in %q", want, txt)
		}
	}
	if !strings.Contains(PlainDialogText(ApprovalRequest{Kind: "search", Query: "go generics"}), "SEARCH THE WEB?") {
		t.Error("search headline missing")
	}
}

func TestParseWSLPath(t *testing.T) {
	for in, want := range map[string][2]string{
		`\\wsl.localhost\Ubuntu-24.04\home\me\proj`: {"Ubuntu-24.04", "/home/me/proj"},
		`\\wsl$\Ubuntu\`:             {"Ubuntu", "/"},
		`//wsl.localhost/Debian/srv`: {"Debian", "/srv"},
	} {
		d, l, ok := ParseWSLPath(in)
		if !ok || d != want[0] || l != want[1] {
			t.Errorf("ParseWSLPath(%q) = %q %q %v", in, d, l, ok)
		}
	}
	for _, in := range []string{`C:\x`, `\\server\share`, `\\wsl.localhostx\U\x`, `/home/me`} {
		if _, _, ok := ParseWSLPath(in); ok {
			t.Errorf("%q is not a WSL path", in)
		}
	}
	for in, want := range map[string]string{
		`C:\Users\me\AppData\Local\opencode-sandbox\home`: "/mnt/c/Users/me/AppData/Local/opencode-sandbox/home",
		`\\wsl.localhost\Ubuntu\home\me\p\.git\hooks`:     "/home/me/p/.git/hooks",
	} {
		if got := WSLHostPath(in); got != want {
			t.Errorf("WSLHostPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTranslateForWSL(t *testing.T) {
	o := RunOptions{
		HostDir: `\\wsl.localhost\Ubuntu\home\me\proj`, HomeDir: `C:\Users\me\AppData\Local\opencode-sandbox\home`,
		UserConfig: `C:\Users\me\AppData\Roaming\opencode-sandbox\opencode.jsonc`, EnvFile: `C:\Users\me\AppData\Local\opencode-sandbox\run\sandbox.env`,
		GitConfig: `C:\Users\me\.gitconfig`,
		TokenFile: `C:\Users\me\AppData\Local\opencode-sandbox\run\llm-tokens\ocbox-proj-1.env`,
		Protect:   []string{"-v", `\\wsl.localhost\Ubuntu\home\me\proj\.git\hooks:/home/me/proj/.git/hooks:ro`},
	}
	TranslateForWSL(&o)
	want := RunOptions{
		HostDir: "/home/me/proj", HomeDir: "/mnt/c/Users/me/AppData/Local/opencode-sandbox/home",
		UserConfig: "/mnt/c/Users/me/AppData/Roaming/opencode-sandbox/opencode.jsonc", EnvFile: "/mnt/c/Users/me/AppData/Local/opencode-sandbox/run/sandbox.env",
		GitConfig: "/mnt/c/Users/me/.gitconfig",
		TokenFile: "/mnt/c/Users/me/AppData/Local/opencode-sandbox/run/llm-tokens/ocbox-proj-1.env",
		Protect:   []string{"-v", "/home/me/proj/.git/hooks:/home/me/proj/.git/hooks:ro"},
	}
	if !reflect.DeepEqual(o, want) {
		t.Errorf("got  %+v\nwant %+v", o, want)
	}
	// a docker volume as home stays a volume name
	v := RunOptions{HostDir: `\\wsl.localhost\Ubuntu\p`, HomeDir: "ocbox-home-p-0123456789ab"}
	TranslateForWSL(&v)
	if v.HomeDir != "ocbox-home-p-0123456789ab" {
		t.Errorf("volume home translated to %q", v.HomeDir)
	}
	// the project keeps its Linux path inside the container
	args := strings.Join(BuildRunArgs(o), " ")
	if !strings.Contains(args, "-v /home/me/proj:/home/me/proj -w /home/me/proj") {
		t.Errorf("project mount wrong: %s", args)
	}
	// docker in the distribution reads the env files itself: none of them
	// under a Windows path
	if !strings.Contains(args, "--env-file /mnt/c/Users/me/AppData/Local/opencode-sandbox/run/sandbox.env "+
		"--env-file /mnt/c/Users/me/AppData/Local/opencode-sandbox/run/llm-tokens/ocbox-proj-1.env") || strings.Contains(args, `C:\`) {
		t.Errorf("a Windows path is left in the call: %s", args)
	}
}

func TestTaskDialogText(t *testing.T) {
	ins, content, footer := TaskDialogText(ApprovalRequest{Kind: "fetch", Host: "pkg.go.dev", URL: "https://pkg.go.dev/time\u202e", Project: `C:\Users\me\shop`, WaitingSame: 2})
	if ins != "Read a web page?  –  shop" {
		t.Errorf("instruction %q", ins)
	}
	if !strings.HasPrefix(content, "Host:\n      pkg.go.dev\n\nURL:\n      https://pkg.go.dev/time\\u202e\n\nProject:\n      C:\\Users\\me\\shop") || strings.Contains(content, "\u202e") {
		t.Errorf("content %q", content)
	}
	if !strings.HasPrefix(footer, "2 more from this project waiting.") {
		t.Errorf("footer %q", footer)
	}
	if ins, _, _ := TaskDialogText(ApprovalRequest{Kind: "search", Query: "x", Project: "/p/app"}); ins != "Search the web?  –  app" {
		t.Errorf("search instruction %q", ins)
	}
}

func TestWindowsSystemDirs(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	// nothing set: the standard locations are protected anyway
	got := WindowsSystemDirs(env(nil))
	if strings.Join(got, "|") != `C:\Windows|C:\Program Files|C:\Program Files (x86)|C:\ProgramData` {
		t.Errorf("defaults = %q", got)
	}
	// Windows on D: (or moved folders): both the variable and the default
	got = WindowsSystemDirs(env(map[string]string{"SystemRoot": `D:\Windows`, "ProgramFiles": `C:\Program Files\`}))
	if strings.Join(got, "|") != `D:\Windows|C:\Windows|C:\Program Files|C:\Program Files (x86)|C:\ProgramData` {
		t.Errorf("dirs = %q", got)
	}
	d := WindowsDirs{Home: `C:\Users\me`, System: WindowsSystemDirs(env(nil))}
	for _, dir := range []string{`C:\Windows\System32`, `c:\programdata\docker`, `C:\Program Files (x86)\x`} {
		if err := CheckWorkdirWindows(dir, d); err == nil {
			t.Errorf("%s should be refused without environment variables", dir)
		}
	}
}
