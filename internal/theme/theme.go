// Package theme is the single shared color palette for the launcher UI and
// setup wizard. It depends on nothing but SDL so every package — including
// wizard, which must not import ui — renders the same colors from one source
// of truth instead of carrying duplicate copies.
package theme

import "github.com/jupiterrider/purego-sdl3/sdl"

// Names are roles, not hues: each says what the color is used for.
var (
	// Amber is the gold accent for titles, warnings and highlights.
	Amber = sdl.Color{R: 210, G: 145, B: 72, A: 255}
	// Muted is the dim grey for secondary text and icons.
	Muted = sdl.Color{R: 150, G: 150, B: 150, A: 255}
	// Grey is the neutral grey for status text.
	Grey = sdl.Color{R: 180, G: 180, B: 180, A: 255}
	// Red is the error color.
	Red = sdl.Color{R: 220, G: 80, B: 80, A: 255}
	// Green is the success color.
	Green = sdl.Color{R: 120, G: 200, B: 120, A: 255}
)
