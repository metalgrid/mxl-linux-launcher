package uui

import (
	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"
)

// ButtonSkin supplies optional nine-slice assets for each visual button state.
// Missing state assets fall back toward Normal; if no applicable asset exists,
// Button uses its built-in rounded panel rendering.
type ButtonSkin struct {
	Normal         *NineSlice
	Hover          *NineSlice
	Pressed        *NineSlice
	Primary        *NineSlice
	PrimaryHover   *NineSlice
	PrimaryPressed *NineSlice
}

// Close releases all distinct nine-slice assets in the skin.
func (s *ButtonSkin) Close() {
	if s == nil {
		return
	}
	seen := make(map[*NineSlice]struct{}, 6)
	for _, asset := range []*NineSlice{s.Normal, s.Hover, s.Pressed, s.Primary, s.PrimaryHover, s.PrimaryPressed} {
		if asset == nil {
			continue
		}
		if _, ok := seen[asset]; ok {
			continue
		}
		seen[asset] = struct{}{}
		asset.Close()
	}
}

func (s *ButtonSkin) asset(primary, hover, pressed bool) *NineSlice {
	if s == nil {
		return nil
	}
	if primary {
		if pressed && s.PrimaryPressed.usable() {
			return s.PrimaryPressed
		}
		if pressed && s.Pressed.usable() {
			return s.Pressed
		}
		if hover && s.PrimaryHover.usable() {
			return s.PrimaryHover
		}
		if s.Primary.usable() {
			return s.Primary
		}
	}
	if pressed && s.Pressed.usable() {
		return s.Pressed
	}
	if hover && s.Hover.usable() {
		return s.Hover
	}
	if s.Normal.usable() {
		return s.Normal
	}
	return nil
}

// Button is a clickable rounded pill. It covers the launcher's three button
// shapes via optional fields: icon-only (settings gear), text-only (PLAY),
// icon+text (social nav). Primary selects the red PLAY style. Panel=false
// draws just the icon without a background outline. Skin optionally
// replaces the built-in panel with stateful nine-slice assets.
type Button struct {
	Rect         sdl.Rect
	Tex          *sdl.Texture // optional label
	Icon         *sdl.Texture // optional icon, drawn left of the label
	IconW, IconH int32        // optional logical icon size; 0 uses texture pixels
	Primary      bool         // red "play" style instead of the default dark pill
	Panel        bool         // draw the rounded background panel
	Radius       int32        // logical corner radius; 0 = default 8
	Skin         *ButtonSkin  // optional stateful nine-slice panel
	OnClick      func()
	hover        bool
	pressed      bool
}

func NewButton(r *sdl.Renderer, font *ttf.Font, label string, x, y, w, h int32) (*Button, error) {
	tex, err := TextTexture(r, font, label, sdl.Color{R: 210, G: 210, B: 210, A: 255})
	if err != nil {
		return nil, err
	}
	return &Button{Rect: sdl.Rect{X: x, Y: y, W: w, H: h}, Tex: tex, Panel: true}, nil
}

func NewIconButton(icon *sdl.Texture, x, y, w, h int32) *Button {
	return &Button{
		Rect: sdl.Rect{X: x, Y: y, W: w, H: h},
		Icon: icon, IconW: w, IconH: h,
		Panel: false,
	}
}

// Destroy frees the label and icon textures. The Skin is owned elsewhere
// (often shared by many buttons) and is deliberately left alone. Nil-safe.
func (b *Button) Destroy() {
	for _, tex := range []*sdl.Texture{b.Tex, b.Icon} {
		if tex != nil {
			destroyTexture(tex)
		}
	}
	b.Tex, b.Icon = nil, nil
}

func (b *Button) SetRect(r sdl.Rect)   { b.Rect = r }
func (b *Button) Size() (int32, int32) { return b.Rect.W, b.Rect.H }
func (b *Button) PointerAt(x, y float32) bool {
	return b.OnClick != nil && Hit(x, y, b.Rect)
}

func (b *Button) Handle(e sdl.Event) {
	switch e.Type() {
	case sdl.EventMouseMotion:
		m := e.Motion()
		b.hover = Hit(m.X, m.Y, b.Rect)
	case sdl.EventMouseButtonDown:
		m := e.Button()
		if m.Button == uint8(sdl.ButtonLeft) {
			b.hover = Hit(m.X, m.Y, b.Rect)
			b.pressed = b.hover
		}
	case sdl.EventMouseButtonUp:
		m := e.Button()
		if m.Button != uint8(sdl.ButtonLeft) {
			return
		}
		inside := Hit(m.X, m.Y, b.Rect)
		armed := b.pressed
		b.pressed = false
		b.hover = inside
		if armed && inside && b.OnClick != nil {
			b.OnClick()
		}
	}
}

func (b *Button) Draw(r *sdl.Renderer, scale float32) {
	dst := Phys(b.Rect.X, b.Rect.Y, b.Rect.W, b.Rect.H, scale)

	if b.Panel {
		if skin := b.Skin.asset(b.Primary, b.hover, b.pressed && b.hover); skin != nil {
			skin.Draw(r, b.Rect, scale)
		} else {
			b.drawDefaultPanel(r, dst, scale)
		}
	}

	// Content (icon and/or label) laid out as a centred group.
	var tw, th, iw, ih int32
	if b.Tex != nil {
		tw, th = texSize(b.Tex)
	}
	if b.Icon != nil {
		iw, ih = texSize(b.Icon)
		if b.IconW > 0 {
			iw = int32(float32(b.IconW) * scale)
		}
		if b.IconH > 0 {
			ih = int32(float32(b.IconH) * scale)
		}
	}
	gap := int32(0)
	if b.Tex != nil && b.Icon != nil {
		gap = int32(9 * scale)
	}
	curX := dst.X + (dst.W-(iw+gap+tw))/2
	if b.Icon != nil {
		_ = copyTex(r, b.Icon, nil, &sdl.Rect{X: curX, Y: dst.Y + (dst.H-ih)/2, W: iw, H: ih})
		curX += iw + gap
	}
	if b.Tex != nil {
		_ = copyTex(r, b.Tex, nil, &sdl.Rect{X: curX, Y: dst.Y + (dst.H-th)/2, W: tw, H: th})
	}
}

func (b *Button) drawDefaultPanel(r *sdl.Renderer, dst sdl.Rect, scale float32) {
	var fill, border sdl.Color
	pressed := b.pressed && b.hover
	if b.Primary {
		fill = sdl.Color{R: 183, G: 35, B: 35, A: 245}
		border = sdl.Color{R: 240, G: 95, B: 95, A: 130}
		if pressed {
			fill = sdl.Color{R: 150, G: 25, B: 25, A: 255}
		} else if b.hover {
			fill = sdl.Color{R: 202, G: 46, B: 46, A: 255}
		}
	} else {
		fill = sdl.Color{R: 0, G: 0, B: 0, A: 168}
		border = sdl.Color{R: 120, G: 120, B: 120, A: 70}
		if pressed {
			fill = sdl.Color{R: 15, G: 15, B: 15, A: 230}
			border = sdl.Color{R: 180, G: 180, B: 180, A: 120}
		} else if b.hover {
			fill = sdl.Color{R: 45, G: 45, B: 45, A: 215}
			border = sdl.Color{R: 180, G: 180, B: 180, A: 120}
		}
	}
	radius := b.Radius
	if radius == 0 {
		radius = 8
	}
	RoundRect(r, dst, int32(float32(radius)*scale), fill, border)
}
