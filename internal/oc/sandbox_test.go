package oc

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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

// tooLargeFile writes a file that begins with start and is one byte larger
// than ocbox reads of a git file. The rest is a hole.
func tooLargeFile(t *testing.T, p, start string) {
	t.Helper()
	writeFile(t, p, start)
	if err := os.Truncate(p, maxGitFile+1); err != nil {
		t.Fatal(err)
	}
}

// A .git file that is larger than ocbox reads: one that begins like a .git
// file stops the start, because ocbox cannot say where it leads. Any other
// file of that name is no .git file, whatever its size.
func TestGitProtectMountsGitFileTooLarge(t *testing.T) {
	wd, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, wd)
	f := filepath.Join(wd, "sub", ".git")
	tooLargeFile(t, f, "something else")
	if got := gitMounts(t, wd, ExecGit); !slices.Contains(got, roMount(f)) {
		t.Errorf("a large file that is no .git file: not read-only in %q", got)
	}
	tooLargeFile(t, f, "gitdir: ../.git/modules/sub\n")
	_, err := GitProtectMounts(wd, ExecGit, true)
	if err == nil || !strings.Contains(err.Error(), "file too large for ocbox to check\n  "+f+"\n  it has more than 8 MiB\n") {
		t.Errorf("a large .git file: want the refusal with the file, got %v", err)
	}
	// also as the .git of the folder itself
	own, _ := filepath.EvalSymlinks(t.TempDir())
	tooLargeFile(t, filepath.Join(own, ".git"), "gitdir: elsewhere\n")
	if _, err := GitProtectMounts(own, ExecGit, false); err == nil || !strings.Contains(err.Error(), "file too large") {
		t.Errorf("the own .git file: want the refusal, got %v", err)
	}
}

// A commondir that is larger than ocbox reads names no folder: the start
// stops as for one that names another folder, and shows only its start.
func TestGitProtectMountsCommondirTooLarge(t *testing.T) {
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, repo)
	gitMounts(t, repo, ExecGit) // writes the commondir of ocbox
	tooLargeFile(t, filepath.Join(repo, ".git", "commondir"), strings.Repeat("x", 300))
	_, err := GitProtectMounts(repo, ExecGit, true)
	if err == nil || !strings.Contains(err.Error(), "a file points git at another folder") {
		t.Fatalf("want the refusal, got %v", err)
	}
	if !strings.Contains(err.Error(), "points at: "+strings.Repeat("x", 200)+" ...\n") {
		t.Errorf("the message shows more than the start of the file:\n%.400s", err)
	}
}

// A config.worktree that is larger than ocbox reads has content, and a
// config of that size does not say that git reads it.
func TestUnusedWorktreeConfigsTooLarge(t *testing.T) {
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	gitInit(t, repo)
	gd := filepath.Join(repo, ".git")
	cw := filepath.Join(gd, "config.worktree")
	tooLargeFile(t, cw, "\n")
	sources := []string{gd, filepath.Join(gd, "config"), cw}
	if got := unusedWorktreeConfigs(sources); !slices.Equal(got, []string{cw}) {
		t.Errorf("too large, with an empty start: got %q, want it named", got)
	}
	writeFile(t, cw, "[core]\n\tsparseCheckout = true\n")
	tooLargeFile(t, filepath.Join(gd, "config"), "[extensions]\n\tworktreeConfig = true\n")
	if got := unusedWorktreeConfigs(sources); !slices.Equal(got, []string{cw}) {
		t.Errorf("config too large: got %q, want the file named", got)
	}
}

// A small config can make git print gigabytes: the name of a section comes
// again with every setting in it. ExecGit takes no more than its limit and
// ends git.
func TestExecGitLimitsOutput(t *testing.T) {
	dir := t.TempDir()
	gitInit(t, dir)
	f := filepath.Join(dir, "big.config")
	// 100 KiB of name, 400 settings: 39 MiB when listed
	writeFile(t, f, "[includeIf \""+strings.Repeat("a", 100<<10)+"\"]\n"+strings.Repeat("\tpath = x\n", 400))
	out, err := ExecGit(dir, "config", "--file", f, "--null", "--list")
	if !errors.Is(err, errTooLarge) || out != "" {
		t.Errorf("want errTooLarge and no output, got %d bytes, %v", len(out), err)
	}
	// what fits is passed on as before
	small := filepath.Join(dir, "small.config")
	writeFile(t, small, "[a]\n\tb = c\n")
	if out, err := ExecGit(dir, "config", "--file", small, "--list"); err != nil || out != "a.b=c" {
		t.Errorf("a small answer: %q, %v", out, err)
	}
}
