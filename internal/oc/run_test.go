package oc

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// `ocbox open <dir>` passes on only what follows --, like ocbox itself.
func TestOpenPassesOnOnlyBehindDashes(t *testing.T) {
	f := newFakeDocker(t)
	a, _ := f.app()
	if err := a.Open([]string{t.TempDir(), "-c"}); err == nil || !strings.Contains(err.Error(), "[-- <opencode args>]") {
		t.Errorf("err = %v", err)
	}
	if len(f.calls("")) != 0 {
		t.Errorf("docker was called: %v", f.calls(""))
	}
}

func TestBaseImage(t *testing.T) {
	f := newFakeDocker(t)
	f.on("image inspect -f {{.Id}} opencode-sandbox:full", 1, "").on("image inspect -f {{.Id}} reg.example/x/opencode-sandbox:full", 1, "")
	a, _ := f.app()
	a.S.Registry = ""
	if _, err := a.baseImage(f.d, "full"); err == nil || !strings.Contains(err.Error(), "docker load") ||
		!strings.Contains(err.Error(), "OCBOX_REGISTRY") || strings.Contains(err.Error(), "ocbox build") {
		t.Errorf("local image missing: %v", err)
	}
	a.S.Repo = "/src/opencode-sandbox"
	if _, err := a.baseImage(f.d, "full"); err == nil || !strings.Contains(err.Error(), "do: ocbox build full") {
		t.Errorf("local image missing, with a checkout: %v", err)
	}
	a.S.Repo = ""
	a.S.Registry = "reg.example/x"
	if img, err := a.baseImage(f.d, "full"); err != nil || img != "reg.example/x/opencode-sandbox:full" || len(f.calls("pull")) != 1 {
		t.Errorf("pulled %q %v", img, err)
	}
}

func TestRunSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the temp dir is below %LOCALAPPDATA%, which ocbox refuses to mount")
	}
	f := newFakeDocker(t)
	f.on("network inspect -f {{range .IPAM.Config}}", 0, "172.30.0.0/16 \n").
		on("network inspect -f {{range .Containers}}", 0, "ocbox-proxy 172.30.0.2/16\nocbox-fetch 172.30.0.3/16\nocbox-llm 172.30.0.4/16\nocbox-app-1 172.30.0.5/16\n").
		on("inspect -f {{.State.Running}}", 0, "true\n").
		on("run --rm", 3, "")
	a, _ := f.app()
	a.S.Fetch = false // no approval dialog in tests
	os.WriteFile(filepath.Join(a.S.ConfigDir, "opencode.jsonc"), []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(a.S.ConfigDir, "env"), []byte("OCBOX_LLM_API_KEY=k\nOCBOX_SEARCH_API_KEY=s\n"), 0o600)
	proj, _ := filepath.EvalSymlinks(t.TempDir())
	t.Chdir(proj)

	err := a.Run(false, []string{"run", "hello"})
	if code, ok := err.(ExitCode); !ok || code != 3 {
		t.Fatalf("want the session's exit code 3, got %v", err)
	}
	runs := f.calls("run --rm")
	if len(runs) != 1 {
		t.Fatalf("runs = %v", f.calls(""))
	}
	args := runs[0].Args
	name := ContainerName(proj, os.Getpid())
	home := filepath.Join(a.S.DataDir, "homes", HomeKey(proj))
	for _, want := range [][]string{
		{"--name", name}, {"--network", SessionNetwork(name)},
		{"--label", ProjectLabel + "=" + proj},
		{"-v", proj + ":" + proj}, {"-w", proj},
		{"-v", home + ":/home/dev"},
		{"-v", filepath.Join(a.S.ConfigDir, "opencode.jsonc") + ":/home/dev/.config/opencode/opencode.jsonc:ro"},
		{"--env-file", filepath.Join(a.S.DataDir, "run", "sandbox.env")},
		{"--env-file", filepath.Join(llmTokenDir(a.S.DataDir), name+".env")},
		{"-v", filepath.Join(proj, ProjectDir) + ":" + filepath.Join(proj, ProjectDir) + ":ro"},
		{"-v", DraftDir(proj) + ":" + DraftDir(proj)},
		{fakeImageID(a.S.ImageMain("full")), "/usr/local/bin/opencode", "run", "hello"}, {"--label", ImageLabel + "=" + a.S.ImageMain("full")},
	} {
		if !hasArgs(args, want...) {
			t.Errorf("docker run lacks %v:\n%v", want, args)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(a.S.DataDir, "run", "sandbox.env")); strings.Contains(string(data), "OCBOX_SEARCH_API_KEY") {
		t.Error("the search key reached the sandbox env file")
	}
	// cleaned up after the session: network and the proxy's session entry
	if c := f.calls("network rm " + SessionNetwork(name)); len(c) != 1 {
		t.Error("session network not removed")
	}
	if files, _ := filepath.Glob(filepath.Join(sessionDir(a.S.DataDir), "*.txt")); len(files) != 0 {
		t.Errorf("session files left: %v", files)
	}
	// and the session's token for the LLM gateway
	for _, dir := range []string{llmSessionDir(a.S.DataDir), llmTokenDir(a.S.DataDir)} {
		if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 0 {
			t.Errorf("token files left: %v", files)
		}
	}
}

// sessionSignalsFrom lets a test play the platform: what it sends to the
// channel reaches the docker call of a session like a signal.
func sessionSignalsFrom(t *testing.T) chan<- os.Signal {
	t.Helper()
	in := make(chan os.Signal, 4)
	old := sessionNotify
	t.Cleanup(func() { sessionNotify = old })
	sessionNotify = func(c chan os.Signal) func() {
		quit, gone := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(gone)
			for {
				select {
				case s := <-in:
					c <- s
				case <-quit:
					return
				}
			}
		}()
		return func() {
			close(quit)
			<-gone
		}
	}
	return in
}

// A signal that ends the session from outside (terminal closed) removes the
// container, and once more when docker is still there after that: the signal
// can come before the container. Ctrl-C is not such a signal.
func TestRunDockerRemovesTheContainer(t *testing.T) {
	f := newFakeDocker(t).add(fakeRule{Prefix: "run ", Exit: 137, Until: "rm -f session"})
	in := sessionSignalsFrom(t)
	old := removeAgain
	removeAgain = 10 * time.Millisecond
	t.Cleanup(func() { removeAgain = old })
	var removed atomic.Int32
	remove := func() {
		if removed.Add(1) > 1 { // the first time the container is not there yet
			_ = f.d.Quiet("rm", "-f", "session")
		}
	}
	go func() {
		if !f.waiting() {
			return
		}
		in <- os.Interrupt
		time.Sleep(50 * time.Millisecond)
		if n := removed.Load(); n != 0 {
			t.Errorf("Ctrl-C removed the container (%d)", n)
		}
		in <- syscall.SIGTERM
	}()
	code, closed, err := runDocker(f.d.Path, []string{"run", "--name", "session"}, remove)
	if err != nil || !closed || code != 128+int(syscall.SIGTERM) {
		t.Errorf("runDocker = %d, %v, %v, want the exit code of the signal, true, nil", code, closed, err)
	}
	if n := removed.Load(); n < 2 {
		t.Errorf("removed %d times, want it again while docker stays", n)
	}
}

// docker can end before ocbox has looked at the signal that ended both.
func TestRunDockerSeesTheSignalAfterDocker(t *testing.T) {
	f := newFakeDocker(t).on("run ", 3, "")
	removed := 0
	code, closed, err := runDocker(f.d.Path, []string{"run", "--name", "session"}, func() { removed++ })
	if err != nil || closed || code != 3 || removed != 0 {
		t.Errorf("without a signal: %d, %v, %v, removed %d", code, closed, err, removed)
	}
	old := sessionNotify
	t.Cleanup(func() { sessionNotify = old })
	// the signal is in the channel when stop returns, as with signal.Stop
	sessionNotify = func(c chan os.Signal) func() { return func() { c <- syscall.SIGTERM } }
	code, closed, err = runDocker(f.d.Path, []string{"run", "--name", "session"}, func() { removed++ })
	if err != nil || !closed || code != 128+int(syscall.SIGTERM) || removed != 1 {
		t.Errorf("signal with the end: %d, %v, %v, removed %d", code, closed, err, removed)
	}
}

// A session whose terminal was closed: its container is removed, and nobody
// would read its end checks. They are left to the next start in the folder.
func TestRunLeavesEndChecksOfAClosedSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the temp dir is below %LOCALAPPDATA%, which ocbox refuses to mount")
	}
	f := newFakeDocker(t)
	f.on("network inspect -f {{range .IPAM.Config}}", 0, "172.30.0.0/16 \n").
		on("network inspect -f {{range .Containers}}", 0, "ocbox-proxy 172.30.0.2/16\nocbox-fetch 172.30.0.3/16\nocbox-llm 172.30.0.4/16\nocbox-app-1 172.30.0.5/16\n").
		on("inspect -f {{.State.Running}}", 0, "true\n")
	a, out := f.app()
	a.S.Fetch = false
	a.S.EditorReadOnly = true
	os.WriteFile(filepath.Join(a.S.ConfigDir, "opencode.jsonc"), []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(a.S.ConfigDir, "env"), []byte("OCBOX_LLM_API_KEY=k\n"), 0o600)
	proj, _ := filepath.EvalSymlinks(t.TempDir())
	t.Chdir(proj)
	name := ContainerName(proj, os.Getpid())
	// the session runs until its container is removed
	f.add(fakeRule{Prefix: "run --rm", Exit: 137, Until: "rm -f " + name})
	in := sessionSignalsFrom(t)
	go func() {
		if !f.waiting() {
			return
		}
		// what the session leaves: an editor folder that was not there at its start
		if err := os.Mkdir(filepath.Join(proj, ".vscode"), 0o755); err != nil {
			t.Error(err)
		}
		in <- syscall.SIGTERM
	}()
	err := a.Run(true, nil)
	if code, ok := err.(ExitCode); !ok || int(code) != 128+int(syscall.SIGTERM) {
		t.Fatalf("want the exit code of the signal, got %v", err)
	}
	if len(f.calls("rm -f "+name)) == 0 {
		t.Errorf("session container not removed: %v", f.calls(""))
	}
	if strings.Contains(out.String(), "editor settings") {
		t.Errorf("end checks ran for nobody to read:\n%s", out)
	}
	recs := loadSessionRecords(a.S.DataDir)
	if len(recs) != 1 || recs[0].Checked || recs[0].End.IsZero() {
		t.Errorf("record of the session: %+v, want its end and no mark that the checks ran", recs)
	}
	// the rest of the session is cleaned up as after any other
	if c := f.calls("network rm " + SessionNetwork(name)); len(c) != 1 {
		t.Error("session network not removed")
	}
	for _, dir := range []string{llmSessionDir(a.S.DataDir), llmTokenDir(a.S.DataDir)} {
		if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 0 {
			t.Errorf("token files left: %v", files)
		}
	}
	// the next start says what that session left (the fake session ends at
	// once now: the call it waits for is in the log)
	out.Reset()
	if code, ok := a.Run(true, nil).(ExitCode); !ok || code != 137 {
		t.Fatalf("second start: %v", code)
	}
	for _, want := range []string{
		"session ended without its end checks: checking now what it left\n",
		"warning: editor settings created by the session\n  .vscode\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the next start lacks %q:\n%s", want, out)
		}
	}
	if recs := loadSessionRecords(a.S.DataDir); len(recs) != 1 || !recs[0].Checked {
		t.Errorf("record after a session that ended itself: %+v", recs)
	}
}

// The ~/.gitconfig of a session is a file of its own: there while the
// session runs, with what this start was given, and gone after it. With
// one file for all sessions, a start with OCBOX_GITCONFIG=full handed the
// whole git config of the host to every session that ran.
func TestRunGivesTheSessionItsOwnGitConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the temp dir is below %LOCALAPPDATA%, which ocbox refuses to mount")
	}
	// the git config of this test, whatever the machine has
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	writeFile(t, filepath.Join(home, ".gitconfig"), "[user]\n\tname = Jane\n[http]\n\textraHeader = Authorization: t0ken\n")
	f := newFakeDocker(t)
	f.on("network inspect -f {{range .IPAM.Config}}", 0, "172.30.0.0/16 \n").
		on("network inspect -f {{range .Containers}}", 0, "ocbox-proxy 172.30.0.2/16\nocbox-fetch 172.30.0.3/16\nocbox-llm 172.30.0.4/16\nocbox-app-1 172.30.0.5/16\n").
		on("inspect -f {{.State.Running}}", 0, "true\n")
	a, _ := f.app()
	a.S.Fetch = false
	os.WriteFile(filepath.Join(a.S.ConfigDir, "opencode.jsonc"), []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(a.S.ConfigDir, "env"), []byte("OCBOX_LLM_API_KEY=k\n"), 0o600)
	proj, _ := filepath.EvalSymlinks(t.TempDir())
	t.Chdir(proj)
	name := ContainerName(proj, os.Getpid())
	// named after the container of the session, like its token
	own := filepath.Join(a.S.DataDir, "run", "git-configs", name+".gitconfig")
	mount := []string{"-v", own + ":/home/dev/.gitconfig:ro"}
	// the session runs until its container is removed
	f.add(fakeRule{Prefix: "run --rm", Exit: 137, Until: "rm -f " + name})
	in := sessionSignalsFrom(t)
	type seen struct {
		conf string
		mode os.FileMode
	}
	during := make(chan seen, 1)
	go func() {
		if !f.waiting() {
			return
		}
		var s seen
		if fi, err := os.Stat(own); err == nil {
			s.mode = fi.Mode().Perm()
		}
		data, _ := os.ReadFile(own)
		s.conf = string(data)
		during <- s
		in <- syscall.SIGTERM
	}()
	_ = a.Run(true, nil)
	select {
	case s := <-during:
		if !strings.Contains(s.conf, "name = \"Jane\"") || strings.Contains(s.conf, "t0ken") {
			t.Errorf("the file of the session while it runs: %q, want the harmless part", s.conf)
		}
		if s.mode != 0o600 {
			t.Errorf("mode %v, want it readable for the user only", s.mode)
		}
	default:
		t.Fatalf("no session ran: %v", f.calls(""))
	}
	if runs := f.calls("run --rm"); len(runs) != 1 || !hasArgs(runs[0].Args, mount...) {
		t.Errorf("docker run lacks %v:\n%v", mount, runs)
	}
	if fileExists(own) {
		t.Error("the file outlived a session that was ended from outside")
	}
	// A start with the whole config writes it to the file of its own
	// session only, and takes it along at the end. (The fake session ends
	// at once now: the call it waits for is in the log.)
	a.S.GitConfig = "full"
	other := filepath.Join(gitConfigDir(a.S.DataDir), "ocbox-other-2.gitconfig")
	writeFile(t, other, "[user]\n\tname = \"Jane\"\n")
	_ = a.Run(true, nil)
	if runs := f.calls("run --rm"); len(runs) != 2 || !hasArgs(runs[1].Args, mount...) {
		t.Errorf("second start: docker run lacks %v:\n%v", mount, runs)
	}
	if fileExists(own) {
		t.Error("the file outlived its session")
	}
	if data, _ := os.ReadFile(other); string(data) != "[user]\n\tname = \"Jane\"\n" {
		t.Errorf("the file of the session next to it changed: %q", data)
	}
}

// For a project in a WSL distribution, docker runs in the distribution, and
// sandboxDocker rewrites the paths of the call for it (TranslateForWSL). A
// path that is named after that step reaches docker as a Windows path, and
// no test on Linux or in CI starts such a session. So this one reads the
// source: every path TranslateForWSL knows is set in sessionOptions before
// sandboxDocker, and runSession sets none.
func TestSessionPathsAreNamedBeforeTheyAreRewritten(t *testing.T) {
	fset := token.NewFileSet()
	funcs := map[string]*ast.FuncDecl{}
	for _, f := range []string{"winpath.go", "run.go"} {
		tree, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range tree.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok {
				funcs[fd.Name.Name] = fd
			}
		}
	}
	// field is F in "<v>.F" and "<v>.F[i]", "" for anything else
	field := func(e ast.Expr, v string) string {
		if ix, ok := e.(*ast.IndexExpr); ok {
			e = ix.X
		}
		sel, ok := e.(*ast.SelectorExpr)
		if !ok {
			return ""
		}
		if x, ok := sel.X.(*ast.Ident); !ok || x.Name != v {
			return ""
		}
		return sel.Sel.Name
	}
	// assigned calls set for every field of v that fn assigns
	assigned := func(fn *ast.FuncDecl, v string, set func(field string, at token.Pos)) {
		ast.Inspect(fn, func(n ast.Node) bool {
			if as, ok := n.(*ast.AssignStmt); ok {
				for _, lhs := range as.Lhs {
					if f := field(lhs, v); f != "" {
						set(f, as.Pos())
					}
				}
			}
			return true
		})
	}
	paths := map[string]bool{}
	assigned(funcs["TranslateForWSL"], "o", func(f string, _ token.Pos) { paths[f] = true })
	if !paths["HostDir"] || !paths["TokenFile"] || !paths["Protect"] {
		t.Fatalf("TranslateForWSL rewrites %v: the test no longer reads it right", paths)
	}
	options := funcs["sessionOptions"]
	var rewrite token.Pos
	named := map[string]bool{}
	name := func(f string, at token.Pos) {
		if !paths[f] {
			return
		}
		named[f] = true
		if rewrite.IsValid() && at > rewrite {
			t.Errorf("%s: %s is set after sandboxDocker has rewritten the paths", fset.Position(at), f)
		}
	}
	ast.Inspect(options, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if id, ok := n.Fun.(*ast.Ident); ok && id.Name == "sandboxDocker" {
				rewrite = n.Pos()
			}
		case *ast.CompositeLit:
			if id, ok := n.Type.(*ast.Ident); ok && id.Name == "RunOptions" {
				for _, el := range n.Elts {
					if kv, ok := el.(*ast.KeyValueExpr); ok {
						if k, ok := kv.Key.(*ast.Ident); ok {
							name(k.Name, kv.Pos())
						}
					}
				}
			}
		case *ast.AssignStmt:
			for _, lhs := range n.Lhs {
				name(field(lhs, "opts"), n.Pos())
			}
		}
		return true
	})
	if !rewrite.IsValid() {
		t.Fatal("sessionOptions does not call sandboxDocker: the test no longer reads it right")
	}
	for f := range paths {
		if !named[f] {
			t.Errorf("%s: TranslateForWSL rewrites it, but sessionOptions does not set it", f)
		}
	}
	assigned(funcs["runSession"], "opts", func(f string, at token.Pos) {
		if paths[f] {
			t.Errorf("%s: runSession sets %s, after the paths were rewritten: name it in sessionOptions", fset.Position(at), f)
		}
	})
}

func TestRunRefusesHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux paths")
	}
	f := newFakeDocker(t)
	a, _ := f.app()
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	t.Chdir(home)
	if err := a.Run(false, nil); err == nil || !strings.Contains(err.Error(), "this folder is never mounted\n  "+home) {
		t.Errorf("error = %v", err)
	}
	if len(f.calls("run")) != 0 {
		t.Error("started a session in $HOME")
	}
}

func TestRunNeedsUserConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the temp dir is below %LOCALAPPDATA%, which ocbox refuses to mount")
	}
	f := newFakeDocker(t)
	a, _ := f.app()
	a.S.Fetch = false
	t.Chdir(t.TempDir())
	if err := a.Run(false, nil); err == nil || !strings.Contains(err.Error(), "ocbox setup") {
		t.Errorf("error = %v", err)
	}
	if len(f.calls("run --rm")) != 0 {
		t.Error("session started without config")
	}
}

func TestCheckOwnDirs(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	cfg, data := filepath.Join(base, "cfg", "opencode-sandbox"), filepath.Join(base, "data", "opencode-sandbox")
	os.MkdirAll(cfg, 0o755)
	os.MkdirAll(data, 0o755)
	for _, dir := range []string{cfg, data, filepath.Join(data, "homes", "x"), filepath.Join(data, "project-images"),
		filepath.Join(base, "data"), base} {
		if err := checkOwnDirs(dir, cfg, data); err == nil {
			t.Errorf("%s should be refused", dir)
		}
	}
	for _, dir := range []string{filepath.Join(base, "proj"), filepath.Join(base, "data", "opencode-sandbox-tools"), filepath.Join(base, "cfgx")} {
		if err := checkOwnDirs(dir, cfg, data); err != nil {
			t.Errorf("%s should be allowed: %v", dir, err)
		}
	}
	// a symlink to the data dir: ocbox compares resolved paths
	link := filepath.Join(base, "link")
	if os.Symlink(data, link) == nil {
		if err := checkOwnDirs(filepath.Join(base, "data", "opencode-sandbox", "homes"), cfg, link); err == nil {
			t.Error("data dir given as symlink not recognized")
		}
	}
}

func TestRunRefusesOwnDataDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the temp dir is below %LOCALAPPDATA%, which ocbox refuses to mount anyway")
	}
	f := newFakeDocker(t)
	a, _ := f.app()
	a.S.DataDir, _ = filepath.EvalSymlinks(a.S.DataDir)
	homes := filepath.Join(a.S.DataDir, "homes")
	os.MkdirAll(homes, 0o755)
	t.Chdir(homes)
	if err := a.Run(false, nil); err == nil || !strings.Contains(err.Error(), "ocbox's own files") {
		t.Errorf("error = %v", err)
	}
	if len(f.calls("")) != 0 {
		t.Errorf("docker called: %v", f.calls(""))
	}
	// the data folder of the account, when the environment moves the one in
	// use: the confirmed warnings are there
	a.S.AccountDataDir, _ = filepath.EvalSymlinks(t.TempDir())
	t.Chdir(a.S.AccountDataDir)
	if err := a.Run(false, nil); err == nil || !strings.Contains(err.Error(), "ocbox's own files") {
		t.Errorf("in the data folder of the account: error = %v", err)
	}
	if len(f.calls("")) != 0 {
		t.Errorf("docker called: %v", f.calls(""))
	}
}

// docker -v splits at ':': a clear error instead of docker's.
func TestRunRefusesColonInPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("':' is no valid file name character on Windows")
	}
	f := newFakeDocker(t)
	a, _ := f.app()
	dir := filepath.Join(t.TempDir(), "a:b")
	os.Mkdir(dir, 0o755)
	t.Chdir(dir)
	if err := a.Run(false, nil); err == nil || !strings.Contains(err.Error(), "':'") {
		t.Errorf("error = %v", err)
	}
	if len(f.calls("run")) != 0 {
		t.Error("started a session")
	}
}
