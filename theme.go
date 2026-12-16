// Package kino provides the assets bundled with the Kino client.
package kino

import _ "embed"

// DefaultTheme contains the built-in theme in YAML format.
//
//go:embed theme.example.yaml
var DefaultTheme string
