package uui

import (
	"github.com/jupiterrider/purego-sdl3/sdl"
)

// Popup is a modal overlay: a dimmed backdrop with a centered panel containing
// child widgets. Click outside the panel (or call Close) to dismiss. The App
// routes input to the modal exclusively while one is open, so underlying
// widgets are blocked.
type Popup struct {
	W, H     int32    // backdrop (design) size, normally the window size
	Panel    sdl.Rect // logical panel rect within the backdrop
	Children []Widget
	Close    func()
}

func (p *Popup) PointerAt(x, y float32) bool {
	return Hit(x, y, p.Panel) && PointerAtAny(p.Children, x, y)
}

func (p *Popup) Handle(e sdl.Event) {
	if e.Type() == sdl.EventMouseButtonUp {
		m := e.Button()
		if !Hit(m.X, m.Y, p.Panel) {
			if p.Close != nil {
				p.Close()
			}
			return // swallow outside clicks; don't also dispatch to children
		}
	}
	for _, c := range p.Children {
		c.Handle(e)
	}
}

func (p *Popup) Draw(r *sdl.Renderer, scale float32) {
	// Dim backdrop.
	_ = setColor(r, sdl.Color{R: 0, G: 0, B: 0, A: 170})
	_ = fillRect(r, &sdl.Rect{X: 0, Y: 0, W: int32(float32(p.W) * scale), H: int32(float32(p.H) * scale)})

	// Panel.
	panel := Phys(p.Panel.X, p.Panel.Y, p.Panel.W, p.Panel.H, scale)
	RoundRect(r, panel, 10, sdl.Color{R: 20, G: 20, B: 24, A: 245}, sdl.Color{R: 120, G: 120, B: 120, A: 90})

	for _, c := range p.Children {
		c.Draw(r, scale)
	}
}
