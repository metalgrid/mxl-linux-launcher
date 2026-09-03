package uui

import (
	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"
)

// Checkbox is a toggle: a small box plus a label. Clicking anywhere on the box
// or label flips Checked and fires OnChange. Used in the settings popup for
// opt-in flags such as native Wayland.
type Checkbox struct {
	Rect     sdl.Rect // design-space hit box (covers box + label)
	Label    string
	Checked  bool
	OnChange func(bool)

	tex *sdl.Texture // cached label
	box int32        // box edge, design px
}

// NewCheckbox rasterizes the label and sizes the hit box (box + gap + label) in
// design space, using scale to convert the label's physical-pixel size.
func NewCheckbox(r *sdl.Renderer, font *ttf.Font, label string, checked bool, x, y int32, scale float32) (*Checkbox, error) {
	c := &Checkbox{Label: label, Checked: checked, box: 16}
	var err error
	c.tex, err = TextTexture(r, font, label, sdl.Color{R: 200, G: 200, B: 200, A: 255})
	if err != nil {
		return nil, err
	}
	lw, lh := texSize(c.tex) // physical px
	const gap = int32(8)
	c.Rect = sdl.Rect{
		X: x, Y: y,
		W: c.box + gap + int32(float32(lw)/scale),
		H: max(c.box, int32(float32(lh)/scale)),
	}
	return c, nil
}

func (c *Checkbox) Handle(e sdl.Event) {
	if e.Type() != sdl.EventMouseButtonUp {
		return
	}
	m := e.Button()
	if m.Button == uint8(sdl.ButtonLeft) && Hit(m.X, m.Y, c.Rect) {
		c.Checked = !c.Checked
		if c.OnChange != nil {
			c.OnChange(c.Checked)
		}
	}
}

func (c *Checkbox) Draw(r *sdl.Renderer, scale float32) {
	box := Phys(c.Rect.X, c.Rect.Y, c.box, c.box, scale)
	radius := int32(4 * scale)
	if c.Checked {
		RoundRectFill(r, box, radius, sdl.Color{R: 210, G: 145, B: 72, A: 255}) // gold
	} else {
		RoundRectFill(r, box, radius, sdl.Color{R: 0, G: 0, B: 0, A: 168})
	}
	RoundRectOutline(r, box, radius, sdl.Color{R: 120, G: 120, B: 120, A: 90})
	if c.Checked {
		// Checkmark, font-independent: two line segments inside the box.
		setColor(r, sdl.Color{R: 30, G: 30, B: 30, A: 255})
		bx, by := float32(box.X), float32(box.Y)
		bw, bh := float32(box.W), float32(box.H)
		sdl.RenderLine(r, bx+bw*0.25, by+bh*0.55, bx+bw*0.45, by+bh*0.75)
		sdl.RenderLine(r, bx+bw*0.45, by+bh*0.75, bx+bw*0.75, by+bh*0.30)
	}
	if c.tex != nil {
		lw, lh := texSize(c.tex)
		gap := int32(8 * scale)
		lx := box.X + box.W + gap
		ly := box.Y + (box.H-lh)/2
		copyTex(r, c.tex, nil, &sdl.Rect{X: lx, Y: ly, W: lw, H: lh})
	}
}

// Destroy frees the cached label texture. Nil-safe and idempotent.
func (c *Checkbox) Destroy() {
	if c.tex != nil {
		destroyTexture(c.tex)
		c.tex = nil
	}
}

func (c *Checkbox) Size() (int32, int32) { return c.Rect.W, c.Rect.H }
func (c *Checkbox) SetRect(r sdl.Rect)   { c.Rect = r }
func (c *Checkbox) PointerAt(x, y float32) bool {
	return Hit(x, y, c.Rect)
}
