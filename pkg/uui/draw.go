package uui

import (
	"math"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// SDL3 has no native rounded-rectangle primitive. We approximate corners with
// scanlines (cheap; fine for the launcher's small 7-8px radii). ponytail: cache
// the shape as a texture if we ever profile it hot.

// RoundRectFill fills a rounded rectangle.
func RoundRectFill(r *sdl.Renderer, rect sdl.Rect, radius int32, col sdl.Color) {
	if radius <= 0 {
		_ = setColor(r, col)
		_ = fillRect(r, &rect)
		return
	}
	if radius*2 > rect.W {
		radius = rect.W / 2
	}
	if radius*2 > rect.H {
		radius = rect.H / 2
	}
	_ = setColor(r, col)

	// Middle band (full width).
	_ = fillRect(r, &sdl.Rect{X: rect.X, Y: rect.Y + radius, W: rect.W, H: rect.H - 2*radius})
	// Top/bottom edge bands (between corners).
	_ = fillRect(r, &sdl.Rect{X: rect.X + radius, Y: rect.Y, W: rect.W - 2*radius, H: radius})
	_ = fillRect(r, &sdl.Rect{X: rect.X + radius, Y: rect.Y + rect.H - radius, W: rect.W - 2*radius, H: radius})
	// Corner scanlines: narrowest at the very edge, widening to full width.
	for k := int32(0); k < radius; k++ {
		dy := float64(radius - k)
		dx := radius - int32(math.Round(math.Sqrt(float64(radius*radius)-dy*dy)))
		run := sdl.Rect{X: rect.X + dx, Y: rect.Y + k, W: rect.W - 2*dx, H: 1}
		_ = fillRect(r, &run)
		run.Y = rect.Y + rect.H - 1 - k
		_ = fillRect(r, &run)
	}
}

// RoundRectOutline draws a 1px rounded outline.
func RoundRectOutline(r *sdl.Renderer, rect sdl.Rect, radius int32, col sdl.Color) {
	if radius <= 0 {
		_ = setColor(r, col)
		_ = drawRect(r, &rect)
		return
	}
	if radius*2 > rect.W {
		radius = rect.W / 2
	}
	if radius*2 > rect.H {
		radius = rect.H / 2
	}
	_ = setColor(r, col)

	// Left/right verticals across the middle band.
	_ = fillRect(r, &sdl.Rect{X: rect.X, Y: rect.Y + radius, W: 1, H: rect.H - 2*radius})
	_ = fillRect(r, &sdl.Rect{X: rect.X + rect.W - 1, Y: rect.Y + radius, W: 1, H: rect.H - 2*radius})
	// Top/bottom flat horizontals between the corners.
	_ = fillRect(r, &sdl.Rect{X: rect.X + radius, Y: rect.Y, W: rect.W - 2*radius, H: 1})
	_ = fillRect(r, &sdl.Rect{X: rect.X + radius, Y: rect.Y + rect.H - 1, W: rect.W - 2*radius, H: 1})
	// Corner edge pixels.
	for k := int32(0); k < radius; k++ {
		dy := float64(radius - k)
		dx := radius - int32(math.Round(math.Sqrt(float64(radius*radius)-dy*dy)))
		y1 := rect.Y + k
		y2 := rect.Y + rect.H - 1 - k
		_ = fillRect(r, &sdl.Rect{X: rect.X + dx, Y: y1, W: 1, H: 1})
		_ = fillRect(r, &sdl.Rect{X: rect.X + rect.W - 1 - dx, Y: y1, W: 1, H: 1})
		_ = fillRect(r, &sdl.Rect{X: rect.X + dx, Y: y2, W: 1, H: 1})
		_ = fillRect(r, &sdl.Rect{X: rect.X + rect.W - 1 - dx, Y: y2, W: 1, H: 1})
	}
}

// RoundRect draws a filled rounded rectangle with a 1px rounded outline.
func RoundRect(r *sdl.Renderer, rect sdl.Rect, radius int32, fill, stroke sdl.Color) {
	RoundRectFill(r, rect, radius, fill)
	RoundRectOutline(r, rect, radius, stroke)
}
