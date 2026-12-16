// Package web embeds the frontend build so the Go binary serves the whole app
// from a single container.
package web

import "embed"

// FS contains the static frontend files.
//
//go:embed index.html admin.html manifest.webmanifest assets
var FS embed.FS
