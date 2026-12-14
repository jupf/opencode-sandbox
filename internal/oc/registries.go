package oc

import (
	"slices"
	"strings"
)

// The proxy image allows no package registry. `ocbox project init` lists
// the registries of the project's image variant in .sandbox/allowlist.txt,
// where the project asks for them and the user agrees once.
type registryGroup struct {
	Name     string
	Variants []string // nil: every variant (the tool is in the base image)
	Hosts    []string
}

var registryGroups = []registryGroup{
	{"Python (pip, uv)", nil, []string{"pypi.org", "files.pythonhosted.org"}},
	{"Node (npm, pnpm, yarn)", []string{"node", "full", "browser"}, []string{"registry.npmjs.org", "registry.yarnpkg.com"}},
	{"Java (Maven, Gradle)", []string{"java", "full"}, []string{"repo.maven.apache.org", "repo1.maven.org",
		"plugins.gradle.org", "plugins-artifacts.gradle.org", "services.gradle.org", "downloads.gradle.org"}},
	{".NET (NuGet)", []string{"dotnet", "full"}, []string{"api.nuget.org", "globalcdn.nuget.org"}},
}

// RegistryHosts are the registries the tools of an image variant use.
func RegistryHosts(variant string) []string {
	var hosts []string
	for _, g := range registryGroups {
		if g.Variants == nil || slices.Contains(g.Variants, variant) {
			hosts = append(hosts, g.Hosts...)
		}
	}
	return hosts
}

// RegistryBlock is the part of the allowlist.txt template with the
// registries: those of the variant as entries, the others commented out.
func RegistryBlock(variant string) string {
	var b strings.Builder
	for _, g := range registryGroups {
		on := g.Variants == nil || slices.Contains(g.Variants, variant)
		b.WriteString("\n# " + g.Name)
		if !on {
			b.WriteString(" – not in the variant " + variant)
		}
		b.WriteString("\n")
		for _, h := range g.Hosts {
			if !on {
				b.WriteString("# ")
			}
			b.WriteString(h + "\n")
		}
	}
	return b.String()
}
