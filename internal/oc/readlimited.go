package oc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// Files that ocbox reads at a start although the sandbox, or a repository
// from elsewhere, can have written them: the .git files and configs of the
// repositories in the folder, .sandbox/config and .sandbox/allowlist.txt.
// None of them is read whatever its size. A file with a hole takes no room
// on the disk, and one of a gigabyte would cost every later start in the
// folder that much memory, a larger one the start itself.

const (
	// maxGitFile limits the files of a git directory. Real ones are far
	// smaller: a .git file and commondir hold one path, and a config with
	// ten thousand branches has about one MiB.
	maxGitFile = 8 << 20
	// maxGitOutput limits what ocbox takes from a git command. A config of
	// a few hundred KiB can make 'git config --list' print gigabytes: the
	// name of its section is printed again with every setting in it.
	maxGitOutput = 4 * maxGitFile
	// maxProjectSetting limits .sandbox/config and .sandbox/allowlist.txt.
	maxProjectSetting = 256 << 10
)

var (
	errTooLarge   = errors.New("larger than ocbox reads")
	errNotRegular = errors.New("not a regular file")
)

// readLimited reads the file p if it is a regular file of at most max
// bytes. Of a larger one it returns the first max bytes and errTooLarge,
// for anything else than a regular file errNotRegular: a FIFO would block
// and a device never end. follow: p may be a symlink to a regular file.
// Every error names the file, as those of the system do.
func readLimited(p string, max int, follow bool) ([]byte, error) {
	refuse := func(why error) error { return &fs.PathError{Op: "read", Path: p, Err: why} }
	stat := os.Lstat
	if follow {
		stat = os.Stat
	}
	// before the open, which waits for a writer when p is a FIFO
	fi, err := stat(p)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, refuse(errNotRegular)
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// what was opened, not what was looked at
	if fi, err = f.Stat(); err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, refuse(errNotRegular)
	}
	data, err := readAllSized(f, fi.Size(), int64(max)+1)
	if err != nil {
		return nil, err
	}
	if len(data) > max {
		return data[:max], refuse(errTooLarge)
	}
	return data, nil
}

// tooLarge is the refusal of a start because of the file p: more says what
// of it is larger than ocbox reads.
func tooLarge(p, more string) *Message {
	return note("file too large for ocbox to check").at(p, more).
		do("look at it, then shorten or remove it").why("warnings")
}

// moreThan is the second line of tooLarge for a file above limit.
func moreThan(limit int) string { return "it has more than " + sizeWord(limit) }

// sizeWord is a limit as a message names it: "8 MiB", "256 KiB".
func sizeWord(n int) string {
	if n >= 1<<20 {
		return fmt.Sprintf("%d MiB", n>>20)
	}
	return fmt.Sprintf("%d KiB", n>>10)
}
