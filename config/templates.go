// Package templates embeds the config templates that `oc setup` writes to
// the user's config directory and the project templates of `oc project
// init`, so the binary works without a repo checkout.
package templates

import _ "embed"

//go:embed opencode.example.jsonc
var OpenCodeConfig []byte

//go:embed env.example
var Env []byte

//go:embed settings.example
var Settings []byte

// ProjectDockerfile is the .sandbox/Dockerfile that `oc project init` writes.
//
//go:embed project.Dockerfile
var ProjectDockerfile []byte

// ProjectConfig is the .sandbox/config that `oc project init` writes
// (__VARIANT__ is replaced).
//
//go:embed project.config
var ProjectConfig []byte

// ProjectAllowlist is the .sandbox/allowlist.txt that `oc project init`
// writes (comments only).
//
//go:embed project.allowlist.txt
var ProjectAllowlist []byte
