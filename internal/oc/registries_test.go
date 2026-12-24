package oc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// `ocbox project init <variant>` asks for no registry: allowlist.txt lists
// them all as comments and says which ones the variant has no tools for; the
// proxy image allows none.
func TestProjectInitListsTheRegistriesAsComments(t *testing.T) {
	for variant, foreign := range map[string]string{
		"java": "# Node (npm, pnpm, yarn) – not in the variant java",
		"":     "# Java (Maven, Gradle) – not in the variant base", // the default variant of the test settings: base
	} {
		a, _ := newFakeDocker(t).app()
		a.S.DefaultVariant = "base"
		root := t.TempDir()
		if err := a.projectInit(root, variant); err != nil {
			t.Fatal(err)
		}
		hosts, invalid, raw, err := ProjectRequest(root)
		if len(hosts) != 0 || len(invalid) != 0 || err != nil {
			t.Errorf("%q: hosts %v, invalid %v, %v", variant, hosts, invalid, err)
		}
		if strings.Contains(string(raw), "__") || !strings.Contains(string(raw), foreign) || strings.Contains(string(raw), "# Python (pip, uv) –") {
			t.Errorf("%q: template:\n%s", variant, raw)
		}
		for _, h := range RegistryHosts("full") {
			if !strings.Contains(string(raw), "\n# "+h+"\n") {
				t.Errorf("%q: %s is not in the template as a comment", variant, h)
			}
		}
	}
	if got := strings.Join(RegistryHosts("full"), " "); !strings.Contains(got, "api.nuget.org") || !strings.Contains(got, "registry.npmjs.org") {
		t.Errorf("full: %s", got)
	}
	base, err := os.ReadFile(filepath.Join("..", "..", "proxy", "allowlist.d", "00-base.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if entries := ReadAllowlist(filepath.Join("..", "..", "proxy", "allowlist.d", "00-base.txt")); len(entries) != 0 {
		t.Errorf("the proxy image allows hosts of its own: %v\n%s", entries, base)
	}
}
