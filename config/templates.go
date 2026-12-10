// Package templates embeds the config templates that `oc setup` writes to
// the user's config directory, so the binary works without a repo checkout.
package templates

import _ "embed"

//go:embed opencode.example.jsonc
var OpenCodeConfig []byte

//go:embed env.example
var Env []byte

//go:embed settings.example
var Settings []byte
