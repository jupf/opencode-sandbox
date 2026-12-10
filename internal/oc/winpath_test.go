package oc

import (
	"strings"
	"testing"
)

func TestWindowsContainerPath(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Users\me\proj`:  "/c/Users/me/proj",
		`d:\src\app\`:       "/d/src/app",
		`C:/Users/me/x y`:   "/c/Users/me/x y",
		`C:\`:               "/c",
		`/home/u/app`:       "/home/u/app",
		`\\server\share\x`:  "//server/share/x",
		`relative\path\too`: "relative/path/too",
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
		`\\server\share\proj`, `\\wsl.localhost\Ubuntu\home\me\proj`, `//server/share`, `relative`,
	} {
		if err := CheckWorkdirWindows(dir, d); err == nil {
			t.Errorf("%s should be refused", dir)
		}
	}
	for _, dir := range []string{
		`C:\Users\me\projects\app`, `C:\Users\me\.configuration-tool`, `D:\src\repo`, `C:\Users\me\AppDataTool`, `C:\Windows.old.projects`,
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
	for _, want := range []string{"READ A WEB PAGE?", `C:\Users\me\proj`, "https://evil.example/gpj.exe[2J", "Yes = allow, No = deny"} {
		if !strings.Contains(txt, want) {
			t.Errorf("missing %q in %q", want, txt)
		}
	}
	if !strings.Contains(PlainDialogText(ApprovalRequest{Kind: "search", Query: "go generics"}), "SEARCH THE WEB?") {
		t.Error("search headline missing")
	}
}
