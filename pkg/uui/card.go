package uui

import (
	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"
)

// Card is a news panel: rounded-ish box + title + wrapped body + footer line.
// OnClick is optional and is invoked when the panel is clicked.
type Card struct {
	X, Y, W, H int32 // logical
	Title      *sdl.Texture
	Body       *sdl.Texture
	Footer     *sdl.Texture
	OnClick    func()
}

func NewCard(r *sdl.Renderer, titleF, bodyF, metaF *ttf.Font, x, y, w, h int32, scale float32,
	title, body, footer string) (*Card, error) {
	c := &Card{X: x, Y: y, W: w, H: h}
	var err error
	if c.Title, err = TextTexture(r, titleF, title, sdl.Color{R: 210, G: 145, B: 72, A: 255}); err != nil {
		return nil, err
	}
	if c.Body, err = WrapTexture(r, bodyF, body, sdl.Color{R: 210, G: 210, B: 210, A: 255}, w-20, scale); err != nil {
		return nil, err
	}
	if c.Footer, err = TextTexture(r, metaF, footer, sdl.Color{R: 150, G: 150, B: 150, A: 255}); err != nil {
		return nil, err
	}
	return c, nil
}

// Destroy frees the title/body/footer textures.
func (c *Card) Destroy() {
	for _, tex := range []*sdl.Texture{c.Title, c.Body, c.Footer} {
		if tex != nil {
			destroyTexture(tex)
		}
	}
	c.Title, c.Body, c.Footer = nil, nil, nil
}

func (c *Card) SetRect(r sdl.Rect)   { c.X, c.Y, c.W, c.H = r.X, r.Y, r.W, r.H }
func (c *Card) Size() (int32, int32) { return c.W, c.H }
func (c *Card) PointerAt(x, y float32) bool {
	return c.OnClick != nil && Hit(x, y, sdl.Rect{X: c.X, Y: c.Y, W: c.W, H: c.H})
}

func (c *Card) Handle(e sdl.Event) {
	if c.OnClick == nil || e.Type() != sdl.EventMouseButtonUp {
		return
	}
	m := e.Button()
	if m.Button == uint8(sdl.ButtonLeft) && Hit(m.X, m.Y, sdl.Rect{X: c.X, Y: c.Y, W: c.W, H: c.H}) {
		c.OnClick()
	}
}

func (c *Card) Draw(r *sdl.Renderer, scale float32) {
	panel := Phys(c.X, c.Y, c.W, c.H, scale)
	RoundRect(r, panel, int32(7*scale), sdl.Color{R: 0, G: 0, B: 0, A: 150}, sdl.Color{R: 120, G: 120, B: 120, A: 70})

	var th int32
	if c.Title != nil {
		// Title
		tw, titleH := texSize(c.Title)
		th = titleH
		tx, ty := Pos(c.X+10, c.Y+10, scale)
		_ = copyTex(r, c.Title, nil, &sdl.Rect{X: tx, Y: ty, W: tw, H: titleH})
	}

	if c.Body != nil {
		// Body (already physical-res, wrapped to logical width)
		bw, bh := texSize(c.Body)
		bx, by := Pos(c.X+10, c.Y+16, scale)
		by += th
		_ = copyTex(r, c.Body, nil, &sdl.Rect{X: bx, Y: by, W: bw, H: bh})
	}

	if c.Footer != nil {
		fw, fh := texSize(c.Footer)
		fx, fy := Pos(c.X+10, footerY(c.H, fh, scale), scale)
		_ = copyTex(r, c.Footer, nil, &sdl.Rect{X: fx, Y: fy, W: fw, H: fh})
	}
}

// footerY pins a physical-resolution footer to a fixed 14 design-px margin
// above the card's bottom edge. The height is converted to logical BEFORE the
// subtraction: mixing it in raw made the margin scale-dependent (at 2x the
// footer floated one text-height too high). Pure for unit testing.
func footerY(cardH, footerHPhys int32, scale float32) int32 {
	footerHLog := int32(float32(footerHPhys) / scale)
	return cardH - footerHLog - 14
}
