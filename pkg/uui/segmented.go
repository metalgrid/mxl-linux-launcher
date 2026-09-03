package uui

import (
	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"
)

// Segmented is a multi-option selector (an iOS-style segmented control): a row
// of options where exactly one is active. Used for binary choices like
// "Create new | Use existing".
type Segmented struct {
	X, Y, W, H int32
	Options    []string
	Index      int
	OnChange   func(int)

	font  *ttf.Font
	texs  []*sdl.Texture
	hover int // segment under cursor, or -1
}

func NewSegmented(r *sdl.Renderer, font *ttf.Font, options []string, x, y, w, h int32) (*Segmented, error) {
	s := &Segmented{X: x, Y: y, W: w, H: h, Options: options, font: font, hover: -1}
	for _, o := range options {
		t, err := TextTexture(r, font, o, sdl.Color{R: 210, G: 210, B: 210, A: 255})
		if err != nil {
			return nil, err
		}
		s.texs = append(s.texs, t)
	}
	return s, nil
}

// Destroy frees every option's glyph texture.
func (s *Segmented) Destroy() {
	for _, t := range s.texs {
		if t != nil {
			destroyTexture(t)
		}
	}
	s.texs = nil
}

func (s *Segmented) segW() int32 { return s.W / int32(len(s.Options)) }
func (s *Segmented) PointerAt(x, y float32) bool {
	return len(s.Options) > 0 && Hit(x, y, sdl.Rect{X: s.X, Y: s.Y, W: s.W, H: s.H})
}

func (s *Segmented) Handle(e sdl.Event) {
	n := int32(len(s.Options))
	if n == 0 {
		return
	}
	segW := s.W / n
	switch e.Type() {
	case sdl.EventMouseMotion:
		m := e.Motion()
		s.hover = -1
		if Hit(m.X, m.Y, sdl.Rect{X: s.X, Y: s.Y, W: s.W, H: s.H}) {
			i := (int32(m.X) - s.X) / segW
			if i >= 0 && i < n {
				s.hover = int(i)
			}
		}
	case sdl.EventMouseButtonUp:
		m := e.Button()
		if m.Button == uint8(sdl.ButtonLeft) &&
			Hit(m.X, m.Y, sdl.Rect{X: s.X, Y: s.Y, W: s.W, H: s.H}) {
			i := (int32(m.X) - s.X) / segW
			if i >= 0 && i < n && int(i) != s.Index {
				s.Index = int(i)
				if s.OnChange != nil {
					s.OnChange(s.Index)
				}
			}
		}
	}
}

func (s *Segmented) Draw(r *sdl.Renderer, scale float32) {
	n := int32(len(s.texs))
	if n == 0 {
		return
	}
	// Widgets store design coords; convert to physical for drawing.
	full := Phys(s.X, s.Y, s.W, s.H, scale)
	segW := full.W / n
	radius := int32(6 * scale)
	for i, tex := range s.texs {
		seg := sdl.Rect{X: full.X + int32(i)*segW, Y: full.Y, W: segW, H: full.H}
		active := i == s.Index
		fill := sdl.Color{R: 0, G: 0, B: 0, A: 150}
		border := sdl.Color{R: 120, G: 120, B: 120, A: 80}
		if active {
			fill = sdl.Color{R: 60, G: 60, B: 66, A: 235}
			border = sdl.Color{R: 180, G: 180, B: 180, A: 130}
		} else if i == s.hover {
			fill = sdl.Color{R: 35, G: 35, B: 35, A: 200}
		}
		RoundRectFill(r, seg, radius, fill)
		RoundRectOutline(r, seg, radius, border)
		if tex != nil {
			tw, th := texSize(tex)
			_ = copyTex(r, tex, nil, &sdl.Rect{X: seg.X + (seg.W-tw)/2, Y: seg.Y + (seg.H-th)/2, W: tw, H: th})
		}
	}
}
