package oc

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The documentation is many pages that point at each other: the README, the
// start page and the table of guarantees sum up what the pages on security
// explain. These tests keep the pointers and the quoted texts true, so that a
// summary cannot outlive what it sums up.

// docPages are the pages of the repository, with the path from its root.
func docPages(t *testing.T) map[string]string {
	t.Helper()
	root := filepath.Join("..", "..")
	names := []string{"README.md", "AGENTS.md", "SECURITY.md"}
	err := filepath.WalkDir(filepath.Join(root, "docs"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".md" {
			return err
		}
		rel, err := filepath.Rel(root, path)
		names = append(names, filepath.ToSlash(rel))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]string{}
	for _, n := range names {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(n)))
		if err != nil {
			t.Fatal(err)
		}
		pages[n] = string(data)
	}
	return pages
}

var (
	codeBlock  = regexp.MustCompile("(?s)```.*?```")
	codeSpan   = regexp.MustCompile("`[^`\n]*`")
	docLink    = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	docHeading = regexp.MustCompile(`(?m)^#{1,6} +(.+?) *$`)
	docAnchor  = regexp.MustCompile(`<a id="([^"]+)">`)
)

// anchors are the targets a page offers: its headings the way GitHub names
// them, and the ids it sets itself.
func anchors(page string) map[string]bool {
	out := map[string]bool{}
	for _, m := range docAnchor.FindAllStringSubmatch(page, -1) {
		out[m[1]] = true
	}
	for _, m := range docHeading.FindAllStringSubmatch(codeBlock.ReplaceAllString(page, ""), -1) {
		var b strings.Builder
		for _, r := range strings.ToLower(m[1]) {
			switch {
			case r == ' ':
				b.WriteRune('-')
			case r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r > 127:
				b.WriteRune(r)
			}
		}
		out[b.String()] = true
	}
	return out
}

func TestDocLinksLead(t *testing.T) {
	pages := docPages(t)
	root := filepath.Join("..", "..")
	checked := 0
	for name, page := range pages {
		text := codeSpan.ReplaceAllString(codeBlock.ReplaceAllString(page, ""), "")
		for _, m := range docLink.FindAllStringSubmatch(text, -1) {
			target := m[1]
			if strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") {
				continue
			}
			checked++
			file, anchor, _ := strings.Cut(target, "#")
			to := name
			if file != "" {
				to = filepath.ToSlash(filepath.Join(filepath.Dir(name), file))
				if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(to))); err != nil {
					t.Errorf("%s: link to %s, which does not exist", name, target)
					continue
				}
			}
			if anchor == "" {
				continue
			}
			other, ok := pages[to]
			if !ok {
				t.Errorf("%s: link to %s, a section of a file that is no page", name, target)
			} else if !anchors(other)[anchor] {
				t.Errorf("%s: link to %s, but %s has no such section", name, target, to)
			}
		}
	}
	if checked < 100 {
		t.Errorf("only %d links checked: does the test still read the pages?", checked)
	}
}

// The texts of the repository are English, also those for the AI in the sandbox
// and the one of the automatic pull request. The words are frequent in German
// and do not exist in English, so a sentence nobody translated stands out.
// DER in capitals is a format of certificates.
func TestDocsAreEnglish(t *testing.T) {
	german := regexp.MustCompile(`\b(?:(?i:auch|dem|eine?|ist|kein|nicht|oder|und|wird)|[Dd]er)\b`)
	root := filepath.Join("..", "..")
	texts := docPages(t)
	for _, pattern := range []string{"CLAUDE.md", "image/opencode/AGENTS.md", "image/opencode/skills/*/SKILL.md", ".github/workflows/*.yml"} {
		files, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(pattern)))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: no such file: %v", pattern, err)
		}
		for _, f := range files {
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			texts[strings.TrimPrefix(filepath.ToSlash(f), "../../")] = string(data)
		}
	}
	for name, text := range texts {
		if strings.HasPrefix(name, "docs/pitch/") {
			continue
		}
		for i, line := range strings.Split(docLink.ReplaceAllString(text, "]"), "\n") {
			if word := german.FindString(line); word != "" {
				t.Errorf("%s:%d: %q looks German, the texts of the repository are English", name, i+1, word)
			}
		}
	}
}

// The pages name source files and what is in them. A file that was renamed or
// split would leave its old name in the text.
func TestDocFilesExist(t *testing.T) {
	root := filepath.Join("..", "..")
	var files []string
	for _, dir := range []string{"cmd", "internal", "llm", "fetch", "proxy", "image", "scripts", "tools"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(root, path)
			files = append(files, "/"+filepath.ToSlash(rel))
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	const source = "`((?:[\\w.-]+/)*[\\w.-]+\\.(?:go|py))`"
	named := regexp.MustCompile(source)
	inFile := regexp.MustCompile("`(\\w+)` in " + source)
	checked := 0
	for name, page := range docPages(t) {
		for _, m := range named.FindAllStringSubmatch(page, -1) {
			checked++
			// a page may leave out the folder when the text has named it
			if !slices.ContainsFunc(files, func(f string) bool { return strings.HasSuffix(f, "/"+m[1]) }) {
				t.Errorf("%s names the file %s, which does not exist", name, m[1])
			}
		}
		for _, m := range inFile.FindAllStringSubmatch(page, -1) {
			data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(m[2])))
			if err == nil && !regexp.MustCompile(`\b`+m[1]+`\b`).Match(data) {
				t.Errorf("%s says that %s is in %s, which does not have it", name, m[1], m[2])
			}
		}
	}
	if checked < 100 {
		t.Errorf("only %d file names checked: does the test still read the pages?", checked)
	}
}

// The user guide lists the messages of ocbox with what they mean. A message
// that was reworded or removed would stay in that table.
func TestDocMessagesExist(t *testing.T) {
	page := docPages(t)["docs/reference/messages.md"]
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var source strings.Builder
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		source.Write(data)
	}
	_, table, ok := strings.Cut(page, "| Message from `ocbox` |")
	if !ok {
		t.Fatal("docs/reference/messages.md: no table of the messages")
	}
	table, _, _ = strings.Cut(table, "\n\n")
	row := regexp.MustCompile("(?m)^\\| `([^`]+)` \\|")
	// where the values of a message begin: the table shows examples for them
	value := regexp.MustCompile(` … | \(\d| "|: [a-z]+$|\d`)
	rows := row.FindAllStringSubmatch(table, -1)
	if len(rows) < 15 {
		t.Fatalf("only %d messages in the table: does the test still read it?", len(rows))
	}
	for _, m := range rows {
		text := strings.TrimPrefix(strings.TrimPrefix(m[1], "warning: "), "error: ")
		if loc := value.FindStringIndex(text); loc != nil {
			text = text[:loc[0]]
		}
		// the text as it is, or up to a value the source fills in
		found := strings.Contains(source.String(), `"`+text)
		for words := strings.Fields(text); !found && len(words) > 3; {
			words = words[:len(words)-1]
			found = strings.Contains(source.String(), `"`+strings.Join(words, " ")+" %")
		}
		if !found {
			t.Errorf("docs/reference/messages.md names the message %q, the source has none that begins with %q", m[1], text)
		}
	}
}
