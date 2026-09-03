package uui

import (
	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"
)

// MenuItem is one selectable row of a ContextMenu. A nil OnClick is allowed;
// the row simply closes the menu when chosen.
type MenuItem struct {
	Label   string
	OnClick func()
}

// ContextMenu geometry, in design pixels.
const (
	ctxPad      = int32(8)  // inner padding between panel edge and items
	ctxItemH    = int32(28) // per-item row height
	ctxItemPadX = int32(14) // breathing room flanking the widest label
	ctxMinW     = int32(140)
)

// ContextMenu is a lightweight anchored action list for App's overlay stack:
// it closes on an outside click, Escape, or item selection. Build one via
// App.OpenContextMenu (which owns pop/destroy wiring); constructing it by
// hand requires calling PushOverlay yourself and is discouraged.
type ContextMenu struct {
	Rect sdl.Rect // design-space panel rect

	items   []*Button
	onClose func()

	// Test seams: makeItem creates each row button, measure reports its glyph
	// texture size in physical px. Nil falls through to the SDL paths.
	makeItem func(text string) (*Button, error)
	measure  func(tex *sdl.Texture) (w, h int32)
}

var _ interface{ Destroy() } = (*ContextMenu)(nil)

// OpenContextMenu builds a context menu anchored at design-space x,y (typically
// the right-click position) and pushes it onto the overlay stack. Clamping
// keeps it fully on the visible canvas regardless of window shape.
func (a *App) OpenContextMenu(font *ttf.Font, entries []MenuItem, x, y int32) error {
	pw, ph := int32(0), int32(0)
	sdl.GetRenderOutputSize(a.Renderer, &pw, &ph)
	canvasW := max(int32(float32(pw)/a.Scale), 1)
	canvasH := max(int32(float32(ph)/a.Scale), 1)

	m := &ContextMenu{onClose: a.PopOverlay}
	m.setDefaults(a.Renderer, font)
	if err := m.layout(entries, x, y, a.Scale, canvasW, canvasH); err != nil {
		return err
	}
	a.PushOverlay(m)
	return nil
}

// setDefaults installs the production button factory and glyph measurer.
func (m *ContextMenu) setDefaults(r *sdl.Renderer, font *ttf.Font) {
	m.makeItem = func(text string) (*Button, error) {
		return NewButton(r, font, text, 0, 0, 10, ctxItemH)
	}
	m.measure = texSize
}

// OpenContextMenuAbove anchors the menu's BOTTOM edge to design-space (x, y) —
// typically the triggering button's top edge — so it always grows upward,
// regardless of available space below.
func (a *App) OpenContextMenuAbove(font *ttf.Font, entries []MenuItem, x, y int32) error {
	pw, ph := int32(0), int32(0)
	sdl.GetRenderOutputSize(a.Renderer, &pw, &ph)
	canvasW := max(int32(float32(pw)/a.Scale), 1)
	canvasH := max(int32(float32(ph)/a.Scale), 1)

	m := &ContextMenu{onClose: a.PopOverlay}
	m.setDefaults(a.Renderer, font)
	if err := m.layoutAbove(entries, x, y, a.Scale, canvasW, canvasH); err != nil {
		return err
	}
	a.PushOverlay(m)
	return nil
}

// layout measures, clamps against the canvas, places item rects and wires
// their click handlers. Runs once, at construction time. The anchor opens
// downward with the flip-up fallback when it cannot fit below.
func (m *ContextMenu) layout(entries []MenuItem, x, y int32,
	scale float32, canvasW, canvasH int32) error {
	return m.position(entries, x, y, scale, canvasW, canvasH, false)
}

// layoutAbove is layout with a pinned top edge: the menu's bottom sits at the
// anchor y and it grows upward unconditionally.
func (m *ContextMenu) layoutAbove(entries []MenuItem, x, y int32,
	scale float32, canvasW, canvasH int32) error {
	return m.position(entries, x, y, scale, canvasW, canvasH, true)
}

func (m *ContextMenu) position(entries []MenuItem, x, y int32,
	scale float32, canvasW, canvasH int32, above bool) error {
	if scale <= 0 {
		scale = 1
	}

	type row struct {
		b      *Button
		labelW int32 // logical width of the glyphs
	}

	rows := make([]row, 0, len(entries))
	maxLabelW := int32(0)
	for _, e := range entries {
		b, err := m.makeItem(e.Label)
		if err != nil {
			return err
		}
		wPhys, _ := m.measure(b.Tex)
		wLog := int32(float32(wPhys) / scale)
		maxLabelW = max(maxLabelW, wLog)
		rows = append(rows, row{b: b, labelW: wLog})
	}

	menuW := max(ctxMinW, maxLabelW+2*(ctxPad+ctxItemPadX))
	menuH := 2*ctxPad + ctxItemH*int32(len(rows))

	// Anchoring: auto mode flips the opening upward when the menu cannot fit
	// below the anchor; explicit above-mode pins the menu's BOTTOM edge to the
	// anchor so footer triggers get a stable popover regardless of item count.
	ay := y
	if above || y+menuH > canvasH {
		ay = y - menuH
	}
	px, py := fitInto(x, ay, menuW, menuH, canvasW, canvasH)
	m.Rect = sdl.Rect{X: px, Y: py, W: menuW, H: menuH}

	for i, rr := range rows {
		action := entries[i].OnClick
		rr.b.OnClick = func() {
			if action != nil {
				action()
			}
			m.finish()
		}
		rr.b.Rect = sdl.Rect{
			X: m.Rect.X + ctxPad,
			Y: m.Rect.Y + ctxPad + ctxItemH*int32(i),
			W: menuW - 2*ctxPad,
			H: ctxItemH,
		}
		m.items = append(m.items, rr.b)
	}
	return nil
}

// finish closes the menu exactly once: guards both double triggers in one
// event (outside-up landing after Escape) and stale callbacks.
func (m *ContextMenu) finish() {
	if m.onClose == nil {
		return
	}
	fn := m.onClose
	m.onClose = nil
	fn()
}

// Handle implements exclusive-layer input. Outside mouse-UP closes; Down is
// let through so buttons can arm presses. Escape closes without side effects.
func (m *ContextMenu) Handle(e sdl.Event) {
	switch e.Type() {
	case sdl.EventKeyDown:
		if e.Key().Key == sdl.KeycodeEscape {
			m.finish()
			return
		}
	case sdl.EventMouseButtonUp:
		pt := e.Button()
		if !Hit(pt.X, pt.Y, m.Rect) {
			m.finish()
			return
		}
	}
	for _, b := range m.items {
		b.Handle(e)
	}
}

// PointerAt reports hand-cursor only over actual items, not dead panel space.
func (m *ContextMenu) PointerAt(x, y float32) bool {
	for i := len(m.items) - 1; i >= 0; i-- {
		if PointerAt(m.items[i], x, y) {
			return true
		}
	}
	return false
}

func (m *ContextMenu) Draw(r *sdl.Renderer, scale float32) {
	panel := Phys(m.Rect.X, m.Rect.Y, m.Rect.W, m.Rect.H, scale)
	RoundRect(r, panel, int32(8*scale),
		sdl.Color{R: 24, G: 24, B: 28, A: 245},
		sdl.Color{R: 120, G: 120, B: 120, A: 110})
	for _, b := range m.items {
		b.Draw(r, scale)
	}
}

// Destroy releases every item's textures (overlay teardown contract).
func (m *ContextMenu) Destroy() {
	for _, b := range m.items {
		b.Destroy()
	}
	m.items = nil
}

// fitInto clamps a w×h box opened at x,y so it lies fully inside the
// 0,0..cw,ch canvas, nudging it left/up past the edges. Pure; tested.
func fitInto(x, y, w, h, cw, ch int32) (int32, int32) {
	if x+w > cw {
		x = cw - w
	}
	if y+h > ch {
		y = ch - h
	}
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	return x, y
}
