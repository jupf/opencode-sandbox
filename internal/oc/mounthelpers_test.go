package oc

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func withCommandLineLimit(t *testing.T, n int) {
	old := commandLineLimit
	commandLineLimit = n
	t.Cleanup(func() { commandLineLimit = old })
}

// mountArgs are the values of -v.
func mountArgs(args []string) (out []string) {
	for i := 1; i < len(args); i++ {
		if args[i-1] == "-v" {
			out = append(out, args[i])
		}
	}
	return out
}

func TestCommandLineLen(t *testing.T) {
	for _, c := range []struct {
		args []string
		min  int // what syscall.EscapeArg makes of them, with a space each
	}{
		{[]string{"run", "a b"}, len(`run "a b" `)},
		{[]string{`{"a":"b"}`}, len(`"{\"a\":\"b\"}" `)},
		{[]string{`a \"b`}, len(`"a \\\"b" `)},
		{[]string{`C:\a b\`}, len(`"C:\a b\\" `)},
		{[]string{"\U0001F600"}, 3},
	} {
		if n := commandLineLen(c.args); n < c.min || n > c.min+8 {
			t.Errorf("%q: %d, want at least %d", c.args, n, c.min)
		}
	}
}

func manyMounts(n int) (protect []string) {
	for i := range n {
		protect = append(protect, "-v", fmt.Sprintf("/p/repo-%03d/.git/hooks:/p/repo-%03d/.git/hooks:ro", i, i))
	}
	return protect
}

func TestMountHelperArgs(t *testing.T) {
	withCommandLineLimit(t, 2000)
	prefix, protect := []string{"docker.exe"}, manyMounts(200)
	var got []string
	calls := mountHelperArgs(prefix, "ocbox-p-1", "sha256:abc", protect)
	for i, c := range calls {
		if n := commandLineLen(append(slices.Clone(prefix), c...)); n > commandLineLimit {
			t.Errorf("call %d has %d characters", i, n)
		}
		if !hasArgs(c, "create", "--name", fmt.Sprintf("ocbox-p-1-mounts-%d", i+1)) || !hasArgs(c, "--label", MountsLabel+"=ocbox-p-1") || c[len(c)-1] != "sha256:abc" {
			t.Errorf("call %d: %v", i, c)
		}
		got = append(got, mountArgs(c)...)
	}
	if len(calls) < 2 || !slices.Equal(got, mountArgs(protect)) {
		t.Errorf("%d calls with %d mounts, want all %d in their order", len(calls), len(got), len(protect)/2)
	}
}

// A short call stays one call, also on Windows.
func TestShortenRunLeavesShortCalls(t *testing.T) {
	withCommandLineLimit(t, 32000)
	f := newFakeDocker(t)
	o := RunOptions{Name: "ocbox-p-1", HostDir: "/p", Image: "sha256:abc", Protect: manyMounts(5)}
	args, remove, err := shortenRun(f.d, &sessionLaunch{dockerPath: f.d.Path}, o)
	if err != nil || remove != nil || !slices.Equal(args, BuildRunArgs(o)) {
		t.Errorf("%v %v", args, err)
	}
	if c := f.calls(""); len(c) != 0 {
		t.Errorf("docker was called: %v", c)
	}
}

func TestShortenRunTooLongAnyway(t *testing.T) {
	withCommandLineLimit(t, 4000)
	f := newFakeDocker(t)
	o := RunOptions{Name: "ocbox-p-1", HostDir: "/p", Image: "sha256:abc", Protect: manyMounts(5), Command: []string{"run", strings.Repeat("x", 5000)}}
	if _, _, err := shortenRun(f.d, &sessionLaunch{dockerPath: f.d.Path}, o); err == nil || !strings.Contains(err.Error(), "docker call too long") {
		t.Errorf("err = %v", err)
	}
	if c := f.calls(""); len(c) != 0 {
		t.Errorf("docker was called: %v", c)
	}
}

func TestShortenRunRemovesHelpersWhenOneFails(t *testing.T) {
	withCommandLineLimit(t, 4000)
	f := newFakeDocker(t).on("create --name ocbox-p-1-mounts-2", 1, "Error: no space left\n")
	o := RunOptions{Name: "ocbox-p-1", HostDir: "/p", Image: "sha256:abc", Protect: manyMounts(200)}
	if _, _, err := shortenRun(f.d, &sessionLaunch{dockerPath: f.d.Path}, o); err == nil || !strings.Contains(err.Error(), "no space left") {
		t.Errorf("err = %v", err)
	}
	if len(f.calls("rm -f -v ocbox-p-1-mounts-1 ocbox-p-1-mounts-2")) != 1 {
		t.Errorf("helpers left: %v", f.calls(""))
	}
}

// A whole start in a folder with many repositories: every protection reaches
// the session, and nothing is left behind.
func TestRunSessionWithManyRepos(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the temp dir is below %LOCALAPPDATA%, which ocbox refuses to mount")
	}
	withCommandLineLimit(t, 6000)
	f := newFakeDocker(t)
	f.on("network inspect -f {{range .IPAM.Config}}", 0, "172.30.0.0/16 \n").
		on("network inspect -f {{range .Containers}}", 0, "ocbox-proxy 172.30.0.2/16\nocbox-fetch 172.30.0.3/16\nocbox-llm 172.30.0.4/16\n").
		on("inspect -f {{.State.Running}}", 0, "true\n")
	a, _ := f.app()
	a.S.Fetch = false
	os.WriteFile(filepath.Join(a.S.ConfigDir, "opencode.jsonc"), []byte("{}"), 0o644)
	proj, _ := filepath.EvalSymlinks(t.TempDir())
	for i := range 20 {
		gd := filepath.Join(proj, fmt.Sprintf("repo-%02d", i), ".git")
		for _, dir := range []string{"objects", "refs"} {
			os.MkdirAll(filepath.Join(gd, dir), 0o755)
		}
		os.WriteFile(filepath.Join(gd, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644)
	}
	t.Chdir(proj)
	if err := a.Run(true, nil); err != nil {
		t.Fatal(err)
	}
	name := ContainerName(proj, os.Getpid())
	runs, creates := f.calls("run --rm"), f.calls("create --name "+name+"-mounts-")
	if len(runs) != 1 || len(creates) < 2 {
		t.Fatalf("%d runs, %d helpers", len(runs), len(creates))
	}
	var mounts, names []string
	for _, c := range creates {
		mounts = append(mounts, mountArgs(c.Args)...)
		names = append(names, c.Args[2])
		if !hasArgs(runs[0].Args, "--volumes-from", c.Args[2]) {
			t.Errorf("the session does not take over the mounts of %s", c.Args[2])
		}
	}
	for i := range 20 {
		hooks := filepath.Join(proj, fmt.Sprintf("repo-%02d", i), ".git", "hooks")
		if !slices.Contains(mounts, hooks+":"+hooks+":ro") {
			t.Errorf("%s is not protected", hooks)
		}
	}
	sandbox := filepath.Join(proj, ProjectDir)
	if !slices.Contains(mounts, sandbox+":"+sandbox+":ro") || !hasArgs(runs[0].Args, "-v", proj+":"+proj) {
		t.Error("project mounts missing")
	}
	if len(f.calls("rm -f -v "+strings.Join(names, " "))) != 1 {
		t.Error("helpers not removed")
	}
}

// The helpers go while the session runs, and also when it never did.
func TestRemoveOnceRunning(t *testing.T) {
	fastForwardWait(t)
	f := newFakeDocker(t).on("inspect -f {{.State.Running}} ocbox-p-1", 0, "true\n").on("inspect -f {{.State.Running}}", 1, "")
	removed := make(chan struct{})
	stop := removeOnceRunning(t.Context(), f.d, "ocbox-p-1", func() { close(removed) })
	<-removed // before stop
	stop()
	n := 0
	stop = removeOnceRunning(t.Context(), f.d, "ocbox-p-2", func() { n++ })
	stop()
	if n != 1 {
		t.Errorf("removed %d times", n)
	}
	removeOnceRunning(t.Context(), f.d, "ocbox-p-3", nil)()
}

func TestPruneMountHelpers(t *testing.T) {
	f := newFakeDocker(t)
	f.on("ps -a --filter label="+MountsLabel, 0, "ocbox-gone-1-mounts-1 ocbox-gone-1\nocbox-gone-1-mounts-2 ocbox-gone-1\n"+
		"ocbox-live-2-mounts-1 ocbox-live-2\nocbox-new-3-mounts-1 ocbox-new-3\nother ocbox-gone-1\nmyapp-mounts-1 myapp\nocbox-gone-1-mounts-x ocbox-gone-1\n").
		on("container inspect ocbox-live-2", 0, "").on("container inspect", 1, "").
		on("network inspect ocbox-new-3-net", 0, "").on("network inspect", 1, "")
	pruneMountHelpers(f.d)
	if c := f.calls("rm"); len(c) != 1 || c[0].String() != "rm -f -v ocbox-gone-1-mounts-1 ocbox-gone-1-mounts-2" {
		t.Errorf("removed: %v", c)
	}
}
