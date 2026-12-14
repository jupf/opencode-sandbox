// Package templates embeds the config templates that `ocbox setup` writes to
// the user's config directory and the project templates of `ocbox project
// init`, so the binary works without a repo checkout.
package templates

import _ "embed"

//go:embed opencode.example.jsonc
var OpenCodeConfig []byte

//go:embed env.example
var Env []byte

//go:embed settings.example
var Settings []byte

// ProjectDockerfile is the .sandbox/Dockerfile that `ocbox project init` writes.
//
//go:embed project.Dockerfile
var ProjectDockerfile []byte

// ProjectBrowserDockerfile is the .sandbox/Dockerfile of `ocbox project init
// browser`: ProjectDockerfile plus a commented block for the Playwright
// version of the project's own end-to-end tests.
//
//go:embed project.browser.Dockerfile
var ProjectBrowserDockerfile []byte

// ProjectConfig is the .sandbox/config that `ocbox project init` writes
// (__VARIANT__ is replaced).
//
//go:embed project.config
var ProjectConfig []byte

// ProjectAllowlist is the .sandbox/allowlist.txt that `ocbox project init`
// writes: comments, and at __REGISTRIES__ the package registries of the
// variant (internal/oc RegistryBlock).
//
//go:embed project.allowlist.txt
var ProjectAllowlist []byte
