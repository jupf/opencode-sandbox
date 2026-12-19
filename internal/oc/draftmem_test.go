package oc

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The draft belongs to the agent and may hold up to 64 MiB. A start only
// asks whether it holds anything, so it must not read it.

func TestDraftWaitingReadsNoContent(t *testing.T) {
	root := t.TempDir()
	if draftWaiting(root) {
		t.Fatal("no draft folder: nothing waits")
	}
	if err := ensureDraftDir(root); err != nil {
		t.Fatal(err)
	}
	dd := DraftDir(root)
	writeFile(t, filepath.Join(dd, buildLogName), "log")
	os.MkdirAll(filepath.Join(dd, "empty", "dirs"), 0o755)
	if draftWaiting(root) {
		t.Error(".gitignore, build.log and empty folders are no draft")
	}
	// a file ocbox cannot read still counts: apply says what is wrong
	p := filepath.Join(dd, "files", "secret")
	writeFile(t, p, "x")
	if runtime.GOOS != "windows" {
		os.Chmod(p, 0)
		defer os.Chmod(p, 0o644)
	}
	if !draftWaiting(root) {
		t.Error("a file in a subfolder is a draft")
	}
}

func TestDraftWaitingCountsWhatApplyRefuses(t *testing.T) {
	root := t.TempDir()
	if err := ensureDraftDir(root); err != nil {
		t.Fatal(err)
	}
	dd := DraftDir(root)
	symlinkOrSkip(t, filepath.Join(t.TempDir(), "x"), filepath.Join(dd, "link"))
	if _, err := LoadDraft(root); err == nil {
		t.Fatal("LoadDraft should refuse the symlink")
	}
	if !draftWaiting(root) {
		t.Error("a draft that apply refuses should still be reported")
	}
}

func TestReadAllSized(t *testing.T) {
	data := []byte(strings.Repeat("abcdefgh", 1000))
	for _, c := range []struct {
		name        string
		size, limit int64
		want        int
	}{
		{"exact size", 8000, 9000, 8000},
		{"file grew", 100, 9000, 8000},
		{"file shrank", 20000, 30000, 8000},
		{"no size", 0, 9000, 8000},
		{"limit", 8000, 500, 500},
		{"negative size", -1, 9000, 8000},
	} {
		got, err := readAllSized(bytes.NewReader(data), c.size, c.limit)
		if err != nil || !bytes.Equal(got, data[:c.want]) {
			t.Errorf("%s: %d bytes, %v; want %d", c.name, len(got), err, c.want)
		}
	}
	if got, err := readAllSized(iotestErr{}, 10, 100); err == nil || string(got) != "ab" {
		t.Errorf("read error: %q %v", got, err)
	}
}

type iotestErr struct{}

func (iotestErr) Read(p []byte) (int, error) { return copy(p, "ab"), io.ErrUnexpectedEOF }

// readTree takes about as much memory as the files hold, not several times
// that (io.ReadAll grows its buffer step by step).
func TestReadTreeAllocatesAboutTheFileSize(t *testing.T) {
	dir := t.TempDir()
	const size = 16 << 20
	if err := os.WriteFile(filepath.Join(dir, "big"), bytes.Repeat([]byte{'x'}, size), 0o644); err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	files, err := readTree(dir, nil)
	runtime.ReadMemStats(&after)
	if err != nil || len(files) != 1 || len(files[0].Data) != size {
		t.Fatalf("readTree: %v %v", len(files), err)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > size*3/2 {
		t.Errorf("readTree allocated %d MiB for a file of %d MiB", got>>20, size>>20)
	}
}
