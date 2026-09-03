package uui

import (
	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"
)

// Status is the outcome of a launcher prerequisite check (path resolved, tool
// installed, dependency present, ...).
type Status int

const (
	StatusUnknown Status = iota // not checked yet
	StatusOK                    // check passed
	StatusBad                   // check failed
)

// StatusRow is one line of a read-only status panel: a muted label ("Wine:"),
// a light value ("/usr/bin/wine"), and a coloured dot on the right. It draws
// in design (logical) coordinates like every other widget; Draw scales them.
type StatusRow struct {
	X, Y, W int32
	label   *sdl.Texture
	value   *sdl.Texture
	status  Status
	// makeTex builds the value texture, defaulting to the SDL path; tests
	// override it to exercise Update's swap/retain lifecycle without a renderer.
	makeTex func(value string) (*sdl.Texture, error)
}

// NewStatusRow rasterizes the label (muted grey) and value (light grey) once,
// at physical resolution. Both textures are cached; Draw only blits them.
func NewStatusRow(r *sdl.Renderer, font *ttf.Font, label, value string, status Status, x, y, w int32) (*StatusRow, error) {
	lt, err := TextTexture(r, font, label, sdl.Color{R: 150, G: 150, B: 150, A: 255})
	if err != nil {
		return nil, err
	}
	vt, err := TextTexture(r, font, value, sdl.Color{R: 200, G: 200, B: 200, A: 255})
	if err != nil {
		sdl.DestroyTexture(lt) // don't leak the label we already built
		return nil, err
	}
	return &StatusRow{X: x, Y: y, W: w, label: lt, value: vt, status: status}, nil
}

// Handle is a no-op: StatusRow is display-only.
func (s *StatusRow) Handle(sdl.Event) {}

// Update rebuilds the value text and flips the status, for live re-validation.
// The replacement is built before the old one is freed and status is flipped
// only on success, so a rasterize failure leaves the prior value on screen with
// a dot still consistent with the visible text.
func (s *StatusRow) Update(r *sdl.Renderer, font *ttf.Font, value string, status Status) error {
	var tex *sdl.Texture
	var err error
	if s.makeTex != nil {
		tex, err = s.makeTex(value)
	} else {
		tex, err = TextTexture(r, font, value, sdl.Color{R: 200, G: 200, B: 200, A: 255})
	}
	if err != nil {
		return err
	}
	if s.value != nil {
		sdl.DestroyTexture(s.value)
	}
	s.value = tex
	s.status = status
	return nil
}

// Destroy frees both cached text textures. Nil-safe and idempotent.
func (s *StatusRow) Destroy() {
	for _, tex := range []*sdl.Texture{s.label, s.value} {
		if tex != nil {
			destroyTexture(tex)
		}
	}
	s.label, s.value = nil, nil
}

// Draw blits the label at the row origin, the value a fixed gap after it, and
// a 12x12 status indicator pinned to the right edge. Textures are physical-
// resolution, so their queried W/H are used directly; positions and the
// indicator rect go through Pos/Phys to scale design coords to physical.
func (s *StatusRow) Draw(r *sdl.Renderer, scale float32) {
	const (
		gap = 20 // design-px between label and value
		sz  = 12 // indicator square, design-px
	)

	// Label at (X, Y).
	lw, lh := texSize(s.label)
	lx, ly := Pos(s.X, s.Y, scale)
	_ = copyTex(r, s.label, nil, &sdl.Rect{X: lx, Y: ly, W: lw, H: lh})

	// Value: gap design-px after the label. lw is physical; back out logical.
	lwLog := int32(float32(lw) / scale)
	vx, vy := Pos(s.X+lwLog+gap, s.Y, scale)
	vw, vh := texSize(s.value)
	_ = copyTex(r, s.value, nil, &sdl.Rect{X: vx, Y: vy, W: vw, H: vh})

	// Indicator at the right edge, vertically centred on the text.
	var col sdl.Color
	switch s.status {
	case StatusOK:
		col = sdl.Color{R: 80, G: 200, B: 80, A: 255}
	case StatusBad:
		col = sdl.Color{R: 200, G: 70, B: 70, A: 255}
	default: // StatusUnknown
		col = sdl.Color{R: 120, G: 120, B: 120, A: 255}
	}
	lhLog := int32(float32(lh) / scale)
	ind := Phys(s.X+s.W-sz, s.Y+(lhLog-sz)/2, sz, sz, scale)
	_ = setColor(r, col)
	_ = fillRect(r, &ind)
}
