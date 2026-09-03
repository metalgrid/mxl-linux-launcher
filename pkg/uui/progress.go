package uui

import (
	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"
)

// ProgressBar is a filled horizontal bar with an optional centered label,
// used for downloads and prefix creation. Frac is 0..1. Not interactive.
type ProgressBar struct {
	X, Y, W, H int32
	Frac       float32
	font       *ttf.Font
	label      string
	labelTex   *sdl.Texture
	// makeTex builds the label texture, defaulting to the SDL path; tests
	// override it to exercise Set's swap/retry lifecycle without a renderer.
	makeTex func(label string) (*sdl.Texture, error)
}

func NewProgressBar(r *sdl.Renderer, font *ttf.Font, x, y, w, h int32) (*ProgressBar, error) {
	return &ProgressBar{X: x, Y: y, W: w, H: h, font: font}, nil
}

// Set updates the fraction and, when the label changed, rebuilds its texture.
// The replacement is built before the old one is freed and p.label is committed
// only on success, so a rasterize failure leaves the prior label on screen and
// p.label stale — the next Set with the same label retries rather than treating
// the failed text as current.
func (p *ProgressBar) Set(r *sdl.Renderer, frac float32, label string) error {
	if frac < 0 {
		frac = 0
	} else if frac > 1 {
		frac = 1
	}
	p.Frac = frac
	if label == p.label {
		return nil
	}
	if label == "" {
		// Clearing can't fail: there is no texture to rasterize.
		if p.labelTex != nil {
			sdl.DestroyTexture(p.labelTex)
			p.labelTex = nil
		}
		p.label = ""
		return nil
	}
	var tex *sdl.Texture
	var err error
	if p.makeTex != nil {
		tex, err = p.makeTex(label)
	} else {
		tex, err = TextTexture(r, p.font, label, sdl.Color{R: 230, G: 230, B: 230, A: 255})
	}
	if err != nil {
		return err
	}
	if p.labelTex != nil {
		sdl.DestroyTexture(p.labelTex)
	}
	p.labelTex = tex
	p.label = label
	return nil
}

// Destroy frees the current label texture.
func (p *ProgressBar) Destroy() {
	if p.labelTex != nil {
		destroyTexture(p.labelTex)
		p.labelTex = nil
	}
	p.label = ""
}

func (p *ProgressBar) Handle(sdl.Event) {}

func (p *ProgressBar) Draw(r *sdl.Renderer, scale float32) {
	dst := Phys(p.X, p.Y, p.W, p.H, scale)
	RoundRect(r, dst, int32(6*scale), sdl.Color{R: 0, G: 0, B: 0, A: 200}, sdl.Color{R: 120, G: 120, B: 120, A: 90})
	if p.Frac > 0 {
		fill := dst
		fill.W = int32(float32(dst.W) * p.Frac)
		_ = setColor(r, sdl.Color{R: 210, G: 145, B: 72, A: 255}) // gold
		// Clip the fill to the rounded bar by drawing rounded then overwriting the right.
		RoundRectFill(r, fill, int32(6*scale), sdl.Color{R: 210, G: 145, B: 72, A: 255})
	}
	if p.labelTex != nil {
		tw, th := texSize(p.labelTex)
		_ = copyTex(r, p.labelTex, nil, &sdl.Rect{X: dst.X + (dst.W-tw)/2, Y: dst.Y + (dst.H-th)/2, W: tw, H: th})
	}
}
