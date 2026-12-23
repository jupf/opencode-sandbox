package oc

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The sandbox skill (image/opencode/skills/sandbox) explains the ocbox
// commands to the agent. It must not fall behind the usage text.
func TestSandboxSkillKnowsAllCommands(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "image", "opencode", "skills", "sandbox", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	skill := string(data)
	var out strings.Builder
	a := &App{S: defaultSettings(), Stdout: &out, Stderr: &out}
	a.usage()
	cmd := regexp.MustCompile(`^  ocbox ([a-z]+)(?: ([a-z]+))?`)
	for _, l := range strings.Split(out.String(), "\n") {
		m := cmd.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		name := "ocbox " + m[1]
		if m[1] == "project" && m[2] != "" {
			name += " " + m[2]
		}
		if !strings.Contains(skill, "`"+name) {
			t.Errorf("the sandbox skill does not mention %q", name)
		}
	}
	// most users have no repo checkout: the agent must not send them to a
	// command that only works with one
	for _, c := range checkoutCommands {
		if strings.Contains(skill, "`ocbox "+c) {
			t.Errorf("the sandbox skill names 'ocbox %s', which needs a repo checkout", c)
		}
	}
	for _, s := range []string{"sandbox", "sandbox-image", "sandbox-browser"} {
		p := filepath.Join("..", "..", "image", "opencode", "skills", s, "SKILL.md")
		data, err := os.ReadFile(p)
		if err != nil || !strings.HasPrefix(string(data), "---\nname: "+s+"\ndescription: ") {
			t.Errorf("%s: needs front matter with name and description: %v", p, err)
		}
	}
}

// Both skills list the variants; a new variant must show up there.
func TestSkillsKnowAllVariants(t *testing.T) {
	for _, s := range []string{"sandbox", "sandbox-image"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "image", "opencode", "skills", s, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range Variants {
			if !strings.Contains(string(data), "`"+v+"`") {
				t.Errorf("skill %s does not mention the variant %q", s, v)
			}
		}
	}
}

// The notes and the skills are English. What a model has just read can decide
// the language of its answer, so each of them has to say that the user does.
func TestAIAnswersInTheUsersLanguage(t *testing.T) {
	dir := filepath.Join("..", "..", "image", "opencode")
	files, err := filepath.Glob(filepath.Join(dir, "skills", "*", "SKILL.md"))
	if err != nil || len(files) < 3 {
		t.Fatalf("skills: %q, %v", files, err)
	}
	for _, f := range append(files, filepath.Join(dir, "AGENTS.md")) {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "answer in the language the user writes in") {
			t.Errorf("%s does not say in which language to answer", f)
		}
	}
}

// image/opencode/AGENTS.md goes to the model in every session: it has to stay
// short, and the managed config and the image have to load it.
func TestAgentNotes(t *testing.T) {
	dir := filepath.Join("..", "..", "image")
	notes, err := os.ReadFile(filepath.Join(dir, "opencode", "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) > 2000 {
		t.Errorf("AGENTS.md has %d bytes: it is sent with every session, details belong in the skills", len(notes))
	}
	for _, want := range []string{"403", "`ocbox allow <host>`", "`ocbox blocked`", "TLS", "`research_fetch`", "`sudo`", "localhost", "`.git/config`"} {
		if !strings.Contains(string(notes), want) {
			t.Errorf("AGENTS.md does not mention %q", want)
		}
	}
	for file, want := range map[string]string{
		filepath.Join("opencode", "managed.jsonc"): `"instructions": ["/etc/opencode/AGENTS.md"]`,
		"Dockerfile": "COPY opencode/AGENTS.md /etc/opencode/AGENTS.md",
	} {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil || !strings.Contains(string(data), want) {
			t.Errorf("%s lacks %q: %v", file, want, err)
		}
	}
}
