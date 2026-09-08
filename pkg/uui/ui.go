// Package ui is a tiny retained-mode widget layer over SDL3/SDL_ttf/SDL_image.
// It exists to prove that the launcher's look (background, animated logo,
// crisp text, buttons, news cards) is ergonomic to build on a draw-it-yourself
// stack instead of Fyne or WebKitGTK.
package uui

import (
	"fmt"
	"io/fs"

	"github.com/jupiterrider/purego-sdl3/img"
	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"
)

// Widget is anything drawable that can also receive input events. SDL3's Event
// is a fixed [128]byte value (not an interface); widgets switch on event.Type()
// and call the typed accessor (e.Motion(), e.Button(), e.Key(), ...).
type Widget interface {
	Handle(sdl.Event)
	Draw(r *sdl.Renderer, scale float32)
}

// PointerTarget is implemented by widgets that should use the launcher's
// clickable-control cursor at the given design-space position.
type PointerTarget interface {
	PointerAt(x, y float32) bool
}

// PointerAt queries one widget without requiring every non-interactive widget
// to implement PointerTarget.
func PointerAt(w Widget, x, y float32) bool {
	t, ok := w.(PointerTarget)
	return ok && t.PointerAt(x, y)
}

// PointerAtAny reports whether any widget under the position is clickable.
func PointerAtAny(widgets []Widget, x, y float32) bool {
	for i := len(widgets) - 1; i >= 0; i-- {
		if PointerAt(widgets[i], x, y) {
			return true
		}
	}
	return false
}

// Font wraps a TTF opened at physical pixel size (logical size pre-multiplied
// by the display scale). Render glyphs at full physical resolution so the
// compositor never upscales them — the Fyne failure mode on Wayland.
type Font struct {
	*ttf.Font
}

func LoadFont(path string, size int, scale float32) (*Font, error) {
	f := ttf.OpenFont(path, float32(size)*scale)
	if f == nil {
		return nil, fmt.Errorf("open font %s: %s", path, sdl.GetError())
	}
	return &Font{Font: f}, nil
}

// Bold toggles synthetic bolding (FreeType glyph emboldening) for fonts that
// ship only one weight, like many display faces. CAUTION: App.Font returns
// cached instances — flipping this mutates the cached font, so only do it on
// a face your widgets exclusively own.
func (f *Font) Bold(on bool) {
	style := ttf.FontStyleFlags(0) // StyleNormal: no special style
	if on {
		style = ttf.StyleBold
	}
	ttf.SetFontStyle(f.Font, style)
}

// TextTexture rasterizes one string with alpha-blended AA (SDL_ttf => FreeType).
// Result is at physical resolution; caller should cache it. Empty text returns a
// nil texture with no error (Label/TextInput guard nil Tex) so lazy-built labels
// can start empty. Use TexSize and CopyTex to measure and draw the current raster.
// App-owned renderers refresh text after resizing; SDL destruction releases the cache.
func TextTexture(r *sdl.Renderer, f *ttf.Font, text string, col sdl.Color) (*sdl.Texture, error) {
	if text == "" {
		return nil, nil
	}
	return newTextRaster(r, f, text, col, 0, 1, false)
}

// WrapTexture renders word-wrapped text (for card bodies). wrapPx is in logical
// pixels; it is scaled internally to physical.
func WrapTexture(r *sdl.Renderer, f *ttf.Font, text string, col sdl.Color, wrapPx int32, scale float32) (*sdl.Texture, error) {
	return newTextRaster(r, f, text, col, wrapPx, scale, true)
}

func newTextRaster(r *sdl.Renderer, f *ttf.Font, text string, col sdl.Color, wrapPx int32, scale float32, wrapped bool) (*sdl.Texture, error) {
	app := textApps[r]
	if app != nil {
		scale = app.Scale
	}
	tex, err := rasterText(r, f, text, col, wrapPx, scale, wrapped)
	if err != nil {
		return nil, err
	}
	if app != nil {
		if err := cacheTextRaster(tex, &textRaster{
			app: app, font: f, text: text, color: col,
			wrap: wrapPx, wrapped: wrapped, scale: scale,
		}); err != nil {
			sdl.DestroyTexture(tex)
			return nil, err
		}
	}
	return tex, nil
}

func rasterText(r *sdl.Renderer, f *ttf.Font, text string, col sdl.Color, wrapPx int32, scale float32, wrapped bool) (*sdl.Texture, error) {
	var surf *sdl.Surface
	if wrapped {
		surf = ttf.RenderTextBlendedWrapped(f, text, 0, col, int32(float32(wrapPx)*scale))
	} else {
		surf = ttf.RenderTextBlended(f, text, 0, col)
	}
	if surf == nil {
		return nil, fmt.Errorf("render text: %s", sdl.GetError())
	}
	defer sdl.DestroySurface(surf)
	tex := sdl.CreateTextureFromSurface(r, surf)
	if tex == nil {
		return nil, fmt.Errorf("texture from surface: %s", sdl.GetError())
	}
	return tex, nil
}

// Phys scales a logical rect to physical pixels (for images / filled panels
// that should stretch with DPI).
func Phys(x, y, w, h int32, scale float32) sdl.Rect {
	return sdl.Rect{
		X: int32(float32(x) * scale),
		Y: int32(float32(y) * scale),
		W: int32(float32(w) * scale),
		H: int32(float32(h) * scale),
	}
}

// Pos scales a logical point to physical (for textures that are already
// physical-resolution, like text).
func Pos(x, y int32, scale float32) (int32, int32) {
	return int32(float32(x) * scale), int32(float32(y) * scale)
}

// Hit reports whether a logical point (mouse coords are logical/design space in
// SDL3) is inside a logical rect.
func Hit(x, y float32, r sdl.Rect) bool {
	return x >= float32(r.X) && x < float32(r.X+r.W) && y >= float32(r.Y) && y < float32(r.Y+r.H)
}

// SDL3 render wrappers absorb the int->float conversion (the launcher models
// coordinates as ints via Phys/Pos; SDL3's 2D renderer speaks float FRects) so
// widget code stays readable.

// toF converts an int Rect to the float FRect SDL3's render API expects. A nil
// Rect passes through as nil (SDL3 reads "whole texture / whole target").
func toF(r *sdl.Rect) *sdl.FRect {
	if r == nil {
		return nil
	}
	return &sdl.FRect{X: float32(r.X), Y: float32(r.Y), W: float32(r.W), H: float32(r.H)}
}

func copyTex(r *sdl.Renderer, t *sdl.Texture, src, dst *sdl.Rect) bool {
	return sdl.RenderTexture(r, resolveTextRaster(t), toF(src), toF(dst))
}

func fillRect(r *sdl.Renderer, dst *sdl.Rect) bool { return sdl.RenderFillRect(r, toF(dst)) }

func drawRect(r *sdl.Renderer, dst *sdl.Rect) bool { return sdl.RenderRect(r, toF(dst)) }

func setColor(r *sdl.Renderer, c sdl.Color) bool {
	return sdl.SetRenderDrawColor(r, c.R, c.G, c.B, c.A)
}

func texSize(t *sdl.Texture) (int32, int32) {
	var w, h float32
	sdl.GetTextureSize(resolveTextRaster(t), &w, &h)
	return int32(w), int32(h)
}

// Exported aliases of the wrappers above, for package main (the d2gl dialog and
// scene builders) which can't reach the unexported versions. Same int-Rect
// convenience, so main-package draw code stays free of float32 noise.
func CopyTex(r *sdl.Renderer, t *sdl.Texture, src, dst *sdl.Rect) bool {
	return copyTex(r, t, src, dst)
}
func FillRect(r *sdl.Renderer, dst *sdl.Rect) bool { return fillRect(r, dst) }
func TexSize(t *sdl.Texture) (int32, int32)        { return texSize(t) }
func SetColor(r *sdl.Renderer, c sdl.Color) bool   { return setColor(r, c) }

type Image struct {
	Tex        *sdl.Texture
	X, Y, W, H int32
}

func NewImage(r *sdl.Renderer, fsys fs.FS, name string, x, y, w, h int32) (*Image, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, fmt.Errorf("load image %s: %w", name, err)
	}
	rw := sdl.IOFromMem(data)
	tex := img.LoadTextureIO(r, rw, true)
	if tex == nil {
		return nil, fmt.Errorf("load image %s: %s", name, sdl.GetError())
	}
	return &Image{Tex: tex, X: x, Y: y, W: w, H: h}, nil
}

// Destroy frees the texture NewImage loaded from the asset FS.
func (i *Image) Destroy() {
	if i.Tex != nil {
		tex := i.Tex
		i.Tex = nil
		destroyTexture(tex)
	}
}

func (i *Image) Handle(sdl.Event) {}
func (i *Image) Draw(r *sdl.Renderer, scale float32) {
	dst := Phys(i.X, i.Y, i.W, i.H, scale)
	_ = copyTex(r, i.Tex, nil, &dst)
}

type Label struct {
	Tex  *sdl.Texture
	X, Y int32
}

func NewLabel(r *sdl.Renderer, f *ttf.Font, text string, col sdl.Color, x, y int32) (*Label, error) {
	tex, err := TextTexture(r, f, text, col)
	if err != nil {
		return nil, err
	}
	return &Label{Tex: tex, X: x, Y: y}, nil
}

func (l *Label) SetRect(r sdl.Rect) { l.X, l.Y = r.X, r.Y }

// Size reports design pixels for text on an App-owned renderer.
func (l *Label) Size() (int32, int32) {
	if l.Tex == nil {
		return 0, 0
	}
	return logicalTextSize(l.Tex)
}

// Destroy frees the cached glyph texture. Nil-safe and idempotent.
func (l *Label) Destroy() {
	if l.Tex != nil {
		tex := l.Tex
		l.Tex = nil
		destroyTexture(tex)
	}
}

func (l *Label) Handle(sdl.Event) {}
func (l *Label) Draw(r *sdl.Renderer, scale float32) {
	if l.Tex == nil {
		return
	}
	w, h := texSize(l.Tex)
	x, y := Pos(l.X, l.Y, scale)
	_ = copyTex(r, l.Tex, nil, &sdl.Rect{X: x, Y: y, W: w, H: h})
}

type Fill struct {
	X, Y, W, H int32
	Col        sdl.Color
}

func (f *Fill) Handle(sdl.Event) {}
func (f *Fill) Draw(r *sdl.Renderer, scale float32) {
	_ = setColor(r, f.Col)
	dst := Phys(f.X, f.Y, f.W, f.H, scale)
	_ = fillRect(r, &dst)
}
