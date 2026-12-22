package oc

import (
	"slices"
	"strings"
)

// The proxy image allows no package registry, and a new project asks for
// none: what a session installs into the system is gone with its container,
// so packages belong into the project image (.sandbox/Dockerfile), which the
// host builds. `ocbox project init` lists the registries in
// .sandbox/allowlist.txt as comments, for a project that needs one at run
// time all the same: whoever removes the "# " asks for it.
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
// registries, all of them commented out; a group whose tools the variant
// does not have says so.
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
			b.WriteString("# " + h + "\n")
		}
	}
	return b.String()
}
