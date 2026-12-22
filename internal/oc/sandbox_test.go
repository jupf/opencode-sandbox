package oc

import (
	"reflect"
	"strings"
	"testing"
)

func TestSplitEnvByteOrderMark(t *testing.T) {
	sb, fe := SplitEnv("\ufeffOCBOX_SEARCH_API_KEY=s\r\nOCBOX_LLM_API_KEY=k\r\n", FetchEnvKeys)
	if strings.Contains(sb, "OCBOX_SEARCH_API_KEY") || fe != "OCBOX_SEARCH_API_KEY=s\n" {
		t.Errorf("sandbox %q, fetcher %q", sb, fe)
	}
}

func TestContainerCommand(t *testing.T) {
	cases := []struct {
		shell bool
		args  []string
		want  []string
	}{
		{false, nil, []string{"/usr/local/bin/opencode", "--standalone"}},
		{false, []string{"-c"}, []string{"/usr/local/bin/opencode", "--standalone", "-c"}},
		{false, []string{"run", "hi"}, []string{"/usr/local/bin/opencode", "run", "hi"}},
		{true, []string{"-c", "id"}, []string{"bash", "-c", "id"}},
	}
	for _, c := range cases {
		if got := ContainerCommand(c.shell, c.args); !reflect.DeepEqual(got, c.want) {
			t.Errorf("ContainerCommand(%v,%v) = %v", c.shell, c.args, got)
		}
	}
}

func TestContainerName(t *testing.T) {
	if got := ContainerName("/x/my project (copy)", 42); got != "ocbox-my-project--copy--42" {
		t.Errorf("got %s", got)
	}
	if got := ContainerName("/x/"+strings.Repeat("a", 50), 1); len(got) != len("ocbox-")+30+len("-1") {
		t.Errorf("not truncated: %s", got)
	}
}

func TestBuildRunArgs(t *testing.T) {
	o := RunOptions{
		Name: "ocbox-app-1", Network: "ocbox-app-1-net", Image: "opencode-sandbox:full", HostDir: "/home/u/app", HomeDir: "/d/home",
		UserConfig: "/c/opencode.jsonc", EnvFile: "/c/env", UserArgs: []string{"--user", "1000:1000"},
		Memory: "8g", Pids: "4096", TmpSize: "4g", Term: "xterm", ColorTerm: "truecolor", TTY: true,
		Protect: []string{"-v", "/home/u/app/.git/hooks:/home/u/app/.git/hooks:ro"},
		Extra:   []string{"-p", "127.0.0.1:3000:3000"},
		Command: []string{"opencode", "--standalone"},
	}
	args := BuildRunArgs(o)
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"run --rm -it --name ocbox-app-1",
		"--network ocbox-app-1-net",
		"--label ocbox-sandbox-project=/home/u/app",
		"--user 1000:1000",
		"--cap-drop ALL --security-opt no-new-privileges",
		"--memory 8g --log-driver none --memory-swap 8g",
		"--read-only",
		"--tmpfs /tmp:exec,mode=1777,size=4g --tmpfs /var/tmp:mode=1777,size=4g",
		"-v /home/u/app:/home/u/app -w /home/u/app",
		"-e HTTPS_PROXY=http://ocbox-proxy:3128",
		"--env-file /c/env",
		`-e OPENCODE_CONFIG_CONTENT={"permissions":[{"action":"external_directory","effect":"allow","resource":"/home/u/app/*"}]}`,
		"/home/u/app/.git/hooks:/home/u/app/.git/hooks:ro",
		"-p 127.0.0.1:3000:3000 opencode-sandbox:full opencode --standalone",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "--cpus") || strings.Contains(joined, ".gitconfig") {
		t.Errorf("unexpected optional args in %s", joined)
	}
	// Docker refuses --memory above --memory-swap: with one of the two from
	// the user, ocbox sets no --memory-swap
	for extra, want := range map[string]bool{"--memory=16g": false, "-m 16g": false, "--memory-swap 10g": false, "--memory-reservation 1g -e X=--memory": true} {
		with := o
		with.Extra = strings.Fields(extra)
		if got := strings.Contains(strings.Join(BuildRunArgs(with), " "), "--memory-swap 8g"); got != want {
			t.Errorf("%s: --memory-swap 8g = %v, want %v", extra, got, want)
		}
	}
	// the image must come after all docker options and before the command
	img := -1
	for i, a := range args {
		if a == o.Image {
			img = i
		}
	}
	if img == -1 || !reflect.DeepEqual(args[img+1:], o.Command) {
		t.Errorf("image/command order wrong: %v", args)
	}
}

func TestMountedDirConfig(t *testing.T) {
	for dir, want := range map[string]string{
		"/home/u/app":         `"resource":"/home/u/app/*"`,
		`/home/u/my "app"`:    `"resource":"/home/u/my \"app\"/*"`,
		"/c/Users/me/work/":   `"resource":"/c/Users/me/work/*"`,
		"/home/u/what?":       "",
		"/home/u/*star*/proj": "",
	} {
		got := MountedDirConfig(dir)
		if want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("MountedDirConfig(%q) = %s, want it to contain %s", dir, got, want)
		}
	}
	if args := strings.Join(BuildRunArgs(RunOptions{HostDir: "/home/u/a?b", Image: "i"}), " "); strings.Contains(args, "OPENCODE_CONFIG_CONTENT") {
		t.Errorf("a wildcard in the path must give no rule: %s", args)
	}
}

func TestSplitEnv(t *testing.T) {
	in := "# keys\nOCBOX_LLM_API_KEY=abc\nOCBOX_SEARCH_API_KEY=tvly-1\n  OCBOX_SEARCH_API_KEY_OLD=x\nOCBOX_SEARCH_API_KEY\n\nOTHER=1"
	sb, fe := SplitEnv(in, FetchEnvKeys)
	if sb != "# keys\nOCBOX_LLM_API_KEY=abc\n  OCBOX_SEARCH_API_KEY_OLD=x\nOTHER=1\n" {
		t.Errorf("sandbox part = %q", sb)
	}
	if fe != "OCBOX_SEARCH_API_KEY=tvly-1\nOCBOX_SEARCH_API_KEY\n" {
		t.Errorf("fetch part = %q", fe)
	}
	if strings.Contains(sb, "tvly-1") {
		t.Error("search key leaked into the sandbox env")
	}
}

func TestSplitEnvLooseSyntax(t *testing.T) {
	// spaces around "=" or a shell "export": still the search key, it must
	// not stay in the sandbox part (and the fetcher gets a line docker reads)
	in := "OCBOX_SEARCH_API_KEY = tvly-1\n  export OCBOX_SEARCH_PROVIDER=brave \nexport OCBOX_LLM_API_KEY=abc\n\tOCBOX_SEARCH_API_KEY\t\n"
	sb, fe := SplitEnv(in, FetchEnvKeys)
	if strings.Contains(sb, "tvly") || strings.Contains(sb, "SEARCH") {
		t.Errorf("search settings left in the sandbox part: %q", sb)
	}
	if fe != "OCBOX_SEARCH_API_KEY=tvly-1\nOCBOX_SEARCH_PROVIDER=brave\nOCBOX_SEARCH_API_KEY\n" {
		t.Errorf("fetch part = %q", fe)
	}
	if sb != "export OCBOX_LLM_API_KEY=abc\n" {
		t.Errorf("sandbox part = %q (other lines stay as written)", sb)
	}
}

func TestSplitEnvCRLF(t *testing.T) {
	sb, fe := SplitEnv("OCBOX_LLM_API_KEY=abc\r\nOCBOX_SEARCH_API_KEY=tvly-1\r\nOCBOX_SEARCH_PROVIDER=brave\r\n", FetchEnvKeys)
	if sb != "OCBOX_LLM_API_KEY=abc\n" || fe != "OCBOX_SEARCH_API_KEY=tvly-1\nOCBOX_SEARCH_PROVIDER=brave\n" {
		t.Errorf("CRLF not stripped: %q %q", sb, fe)
	}
}
