// Package assets embeds the launcher's static resources — background, animated
// logo, fonts, and cursors — so the binary is self-contained and needs no
// filesystem asset lookup at runtime. FS and Open expose them under paths
// relative to this package (e.g. "fonts/RobotoCondensed.ttf").
package assets

import (
	"embed"
	"io/fs"
)

//go:embed background.png logo.gif icon.ico icon.png fonts cursors/*.png ui/*.webp ui/*.png
var embedded embed.FS

// FS returns the read-only tree of bundled assets.
func FS() fs.FS { return embedded }

// Open returns a reader over a bundled asset (path relative to the assets dir).
func Open(name string) (fs.File, error) { return embedded.Open(name) }
