package oc

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRememberRepo(t *testing.T) {
	cfg := t.TempDir()
	var log bytes.Buffer
	a := &App{S: &Settings{ConfigDir: cfg}, Stdout: &log, Stderr: &log}
	settings := filepath.Join(cfg, "settings")
	read := func() string { data, _ := os.ReadFile(settings); return string(data) }

	// no settings file yet: created with OCBOX_REPO
	if err := a.rememberRepo("/src/one"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(), "\nOCBOX_REPO=/src/one\n") {
		t.Fatalf("settings = %q", read())
	}
	// same checkout again: unchanged
	before := read()
	if err := a.rememberRepo("/src/one"); err != nil || read() != before {
		t.Fatalf("second call changed the file: %q %v", read(), err)
	}

	// setup from another (moved, newer) checkout: OCBOX_REPO follows it, the
	// rest of the file stays as it was
	os.WriteFile(settings, []byte("# mine\nOCBOX_MEMORY=4g\nexport OCBOX_REPO=\"/src/old\"  # moved since\nOCBOX_CPUS=2\n"), 0o644)
	if err := a.rememberRepo("/src/new"); err != nil {
		t.Fatal(err)
	}
	if got, want := read(), "# mine\nOCBOX_MEMORY=4g\nOCBOX_REPO=/src/new\nOCBOX_CPUS=2\n"; got != want {
		t.Errorf("settings = %q, want %q", got, want)
	}
	os.WriteFile(settings, []byte("OCBOX_REPO=/src/old\n"), 0o644)
	if err := a.rememberRepo("/src/new"); err != nil || read() != "OCBOX_REPO=/src/new\n" {
		t.Errorf("stale OCBOX_REPO kept: %q %v", read(), err)
	}
	vals, warns, err := ParseSettings(strings.NewReader(read()))
	if err != nil || len(warns) != 0 || vals["OCBOX_REPO"] != "/src/new" {
		t.Errorf("parsed %v %v %v", vals, warns, err)
	}
}
