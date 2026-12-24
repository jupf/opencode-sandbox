package oc

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A file the sandbox can have written: only a regular one, and never more
// of it than the limit, whatever size it has.
func TestReadLimited(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	writeFile(t, p, "12345678")
	if data, err := readLimited(p, 8, false); err != nil || string(data) != "12345678" {
		t.Errorf("a file of exactly the limit: %q, %v", data, err)
	}
	if data, err := readLimited(p, 7, false); !errors.Is(err, errTooLarge) || string(data) != "1234567" {
		t.Errorf("one byte more than the limit: %q, %v, want its start and errTooLarge", data, err)
	}
	writeFile(t, p, "")
	if data, err := readLimited(p, 8, false); err != nil || data == nil || len(data) != 0 {
		t.Errorf("an empty file: %v, %v, want an empty slice that is not nil", data, err)
	}
	// the size of the file does not decide how much memory the read takes
	big := filepath.Join(dir, "big")
	writeFile(t, big, "start")
	if err := os.Truncate(big, 64<<20); err != nil {
		t.Fatal(err)
	}
	data, err := readLimited(big, 1024, false)
	if !errors.Is(err, errTooLarge) || len(data) != 1024 || !strings.HasPrefix(string(data), "start") || cap(data) > 4096 {
		t.Errorf("a file of 64 MiB: %d bytes in a buffer of %d, %v", len(data), cap(data), err)
	}
	if _, err := readLimited(filepath.Join(dir, "missing"), 8, false); !os.IsNotExist(err) {
		t.Errorf("no file: %v", err)
	}
	if _, err := readLimited(dir, 8, true); !errors.Is(err, errNotRegular) {
		t.Errorf("a directory: %v", err)
	}
	if runtime.GOOS == "windows" {
		return // symlinks need privileges there, and there is no mkfifo
	}
	writeFile(t, p, "12345678")
	link := filepath.Join(dir, "link")
	if err := os.Symlink(p, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readLimited(link, 8, false); !errors.Is(err, errNotRegular) {
		t.Errorf("a symlink where none may be: %v", err)
	}
	if data, err := readLimited(link, 8, true); err != nil || string(data) != "12345678" {
		t.Errorf("a symlink that may be followed: %q, %v", data, err)
	}
	// a FIFO: opening it would wait for a writer that never comes
	fifo := filepath.Join(dir, "fifo")
	if err := exec.Command("mkfifo", fifo).Run(); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := readLimited(fifo, 8, true)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, errNotRegular) {
			t.Errorf("a FIFO: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the read of a FIFO blocks")
	}
}

// os.ReadFile takes a file whatever its size, and follows a symlink. That
// is right for the files of ocbox itself and of the user. A file in the
// project folder can come from the sandbox or from a repository from
// elsewhere: it is read with readLimited (or through an os.Root with a
// limit, like the draft). The test reads the source: whoever adds an
// os.ReadFile names here where its file lies.
func TestReadFileOnlyForOwnFiles(t *testing.T) {
	own := map[string]string{ // function: where the files lie that it reads
		"AddHosts":            "allowlists and forwarded ports, config folder",
		"RemoveHosts":         "allowlists and forwarded ports, config folder",
		"addedDates":          "allowlists, config folder",
		"ReadAllowlist":       "allowlists and forwarded ports, config folder",
		"countEntries":        "allowlist of the project, config folder",
		"unseenWarnings":      "data folder",
		"Build":               "certificates in the checkout of ocbox",
		"checkModels":         "models file in the checkout of ocbox",
		"ownCompletionFile":   "completion files of the user's shells",
		"removeCompletions":   "completion files of the user's shells",
		"placeBox":            "position of the dialog, data folder",
		"loadDialogPosition":  "position of the dialog, data folder",
		"doctorApprovals":     "env file of the fetcher, written by ocbox",
		"sandboxGitConfig":    "the user's own ~/.gitconfig",
		"concurrentGitCheck":  "data folder",
		"startGitScan":        "data folder",
		"listDirHomes":        "data folder, next to the homes",
		"homeConfigChanges":   "data folder, next to the homes",
		"builtID":             "file that docker build writes for ocbox",
		"loadKnownImages":     "data folder",
		"Up":                  "env files written by ocbox",
		"llmKey":              "env file, config folder",
		"splitEnvFiles":       "env file, config folder",
		"readLLMLimits":       "data folder",
		"refreshSessionInfra": "data folder",
		"loadApproval":        "data folder",
		"pendingProjectHosts": "answer to a request, data folder",
		"loadSessionRecords":  "data folder",
		"envValue":            "env file, config folder",
		"setEnvValues":        "env file, config folder",
		"installSelf":         "the program itself",
		"rememberRepo":        "settings file, config folder",
		"taskDialogAvailable": "manifest that ocbox wrote, cache folder",
		"offerUpdate":         "data folder",
	}
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no source files: %v", err)
	}
	fset := token.NewFileSet()
	used := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		tree, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range tree.Decls {
			// the function, or the variable that holds one
			name := ""
			switch d := decl.(type) {
			case *ast.FuncDecl:
				name = d.Name.Name
			case *ast.GenDecl:
				for _, s := range d.Specs {
					if v, ok := s.(*ast.ValueSpec); ok && len(v.Names) > 0 {
						name = v.Names[0].Name
					}
				}
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "ReadFile" {
					return true
				}
				if x, ok := sel.X.(*ast.Ident); !ok || x.Name != "os" {
					return true
				}
				used[name] = true
				if own[name] == "" {
					t.Errorf("%s:%d: os.ReadFile in %s. A file of the project is read with readLimited; "+
						"for a file of ocbox or of the user, name the function and the place in this test",
						f, fset.Position(call.Pos()).Line, name)
				}
				return true
			})
		}
	}
	for name := range own {
		if !used[name] {
			t.Errorf("%s no longer calls os.ReadFile: remove it from this test", name)
		}
	}
}
