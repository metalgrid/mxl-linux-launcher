package uui

import (
	"github.com/jupiterrider/purego-sdl3/sdl"
)

// Box-layout engine: a small flex-style VBox/HBox so the launcher scene is
// described as a tree of rows/columns instead of hand-tuned absolute coords.
//
// Coordinate model: layout assigns each child a DESIGN-space sdl.Rect. Children
// draw it into pixel space via Phys(rect, scale) and hit-test the mouse (already
// in design space via App.mouseScale) against the same rect. So the DPI/tiling
// input fix is untouched — layout only computes the rects widgets used to
// hardcode.

// LayoutChild is a Widget that participates in box layout: it reports its
// preferred size and accepts the rect a container assigns. Separate from Widget
// so modal containers (Popup/Wizard) needn't implement it. Row and Col are
// LayoutChildren themselves, so they nest freely.
type LayoutChild interface {
	Widget
	Size() (w, h int32) // preferred size in design px (0 on a flexible axis)
	SetRect(r sdl.Rect) // container assigns final bounds; drawn & hit-tested here
}

// Align is cross-axis placement within a container. AlignInherit (the zero
// value) means "use the container's default cross alignment".
type Align uint8

const (
	AlignInherit Align = 0
	AlignStart   Align = 1
	AlignCenter  Align = 2
	AlignEnd     Align = 3
	AlignFill    Align = 4 // stretch to the container's cross size
)

// Justify is main-axis distribution of leftover space (only meaningful when no
// child is growing, since growers consume all leftover).
type Justify uint8

const (
	JustifyStart        Justify = 0
	JustifyCenter       Justify = 1
	JustifyEnd          Justify = 2
	JustifySpaceBetween Justify = 3
)

// Cell binds a child to its layout params.
type Cell struct {
	Child LayoutChild
	Grow  float32 // 0 = keep Size(), >0 = share leftover main-axis space
	Align Align   // cross-axis; AlignInherit = container default
}

// L wraps a child with a grow weight and optional cross alignment.
func L(c LayoutChild, grow float32, align ...Align) Cell {
	a := AlignInherit
	if len(align) > 0 {
		a = align[0]
	}
	return Cell{Child: c, Grow: grow, Align: a}
}

// packMain distributes boundsLen across cells along the main axis. sizes is the
// intrinsic length of each cell (0 for growers); returns each cell's start
// offset and final length, both relative to 0.
func packMain(sizes []int32, grows []float32, boundsLen, gap int32, just Justify) (starts, lengths []int32) {
	n := len(sizes)
	starts = make([]int32, n)
	lengths = make([]int32, n)
	if n == 0 {
		return
	}
	var fixed, totalGrow float32
	for i := 0; i < n; i++ {
		if grows[i] <= 0 {
			fixed += float32(sizes[i])
		} else {
			totalGrow += grows[i]
		}
	}
	gaps := gap * int32(n-1)
	leftover := float64(boundsLen) - float64(fixed) - float64(gaps)
	if leftover < 0 {
		leftover = 0
	}
	for i := 0; i < n; i++ {
		if grows[i] > 0 && totalGrow > 0 {
			lengths[i] = int32(leftover * float64(grows[i]/totalGrow))
		} else {
			lengths[i] = sizes[i]
		}
	}
	var consumed int32
	for _, l := range lengths {
		consumed += l
	}
	consumed += gaps
	free := boundsLen - consumed
	if free < 0 {
		free = 0
	}
	// Position along main axis. Growers consume leftover, so justify is moot then.
	var x int32
	extraGap := int32(0)
	switch {
	case totalGrow > 0:
		x = 0
	case just == JustifyCenter:
		x = free / 2
	case just == JustifyEnd:
		x = free
	case just == JustifySpaceBetween && n > 1:
		extraGap = free / int32(n-1)
	default:
		x = 0
	}
	for i := 0; i < n; i++ {
		starts[i] = x
		x += lengths[i] + gap + extraGap
	}
	return starts, lengths
}

// crossPlace returns (offset, length) along the cross axis given the child's
// intrinsic cross size, the container's cross span, and alignment.
func crossPlace(childCross, span int32, align Align) (offset, length int32) {
	switch align {
	case AlignFill:
		return 0, span
	case AlignStart:
		return 0, childCross
	case AlignEnd:
		return span - childCross, childCross
	default: // AlignCenter
		return (span - childCross) / 2, childCross
	}
}

type Row struct {
	Bounds  sdl.Rect
	Gap     int32
	Justify Justify
	Cross   Align // default cross (vertical) alignment; AlignCenter if 0
	Cells   []Cell
}

func NewRow() *Row { return &Row{Cross: AlignCenter} }

// Add appends a child with a grow weight and optional cross alignment.
func (r *Row) Add(c LayoutChild, grow float32, align ...Align) *Row {
	r.Cells = append(r.Cells, L(c, grow, align...))
	return r
}

func (r *Row) SetRect(b sdl.Rect) { r.Bounds = b }

// Size returns (contentWidth, maxChildHeight). Width is advisory; the parent Col
// normally forces the row to full canvas width.
func (r *Row) Size() (int32, int32) {
	var w, maxH int32
	for i, c := range r.Cells {
		cw, ch := c.Child.Size()
		w += cw
		if i > 0 {
			w += r.Gap
		}
		if ch > maxH {
			maxH = ch
		}
	}
	return w, maxH
}

func (r *Row) Handle(e sdl.Event) {
	for _, c := range r.Cells {
		c.Child.Handle(e)
	}
}

func (r *Row) PointerAt(x, y float32) bool {
	for i := len(r.Cells) - 1; i >= 0; i-- {
		if PointerAt(r.Cells[i].Child, x, y) {
			return true
		}
	}
	return false
}

func (r *Row) Draw(ren *sdl.Renderer, scale float32) {
	n := len(r.Cells)
	sizes := make([]int32, n)
	grows := make([]float32, n)
	childH := make([]int32, n)
	for i, c := range r.Cells {
		cw, ch := c.Child.Size()
		sizes[i] = cw
		childH[i] = ch
		grows[i] = c.Grow
	}
	starts, lengths := packMain(sizes, grows, r.Bounds.W, r.Gap, r.Justify)
	for i, c := range r.Cells {
		align := c.Align
		if align == AlignInherit {
			align = r.Cross
		}
		offY, h := crossPlace(childH[i], r.Bounds.H, align)
		rect := sdl.Rect{X: r.Bounds.X + starts[i], Y: r.Bounds.Y + offY, W: lengths[i], H: h}
		c.Child.SetRect(rect)
		c.Child.Draw(ren, scale)
	}
}

type Col struct {
	Bounds  sdl.Rect
	Gap     int32
	Justify Justify
	Cross   Align // default cross (horizontal) alignment; AlignFill if 0
	Cells   []Cell
}

func NewCol() *Col { return &Col{Cross: AlignFill} }

func (c *Col) Add(child LayoutChild, grow float32, align ...Align) *Col {
	c.Cells = append(c.Cells, L(child, grow, align...))
	return c
}

func (c *Col) SetRect(b sdl.Rect) { c.Bounds = b }

// Size returns (maxChildWidth, contentHeight). Height is advisory; used by a
// parent to stack this column.
func (c *Col) Size() (int32, int32) {
	var maxW, h int32
	for i, cell := range c.Cells {
		cw, ch := cell.Child.Size()
		if cw > maxW {
			maxW = cw
		}
		h += ch
		if i > 0 {
			h += c.Gap
		}
	}
	return maxW, h
}

func (c *Col) Handle(e sdl.Event) {
	for _, cell := range c.Cells {
		cell.Child.Handle(e)
	}
}

func (c *Col) PointerAt(x, y float32) bool {
	for i := len(c.Cells) - 1; i >= 0; i-- {
		if PointerAt(c.Cells[i].Child, x, y) {
			return true
		}
	}
	return false
}

func (c *Col) Draw(ren *sdl.Renderer, scale float32) {
	n := len(c.Cells)
	sizes := make([]int32, n) // heights
	grows := make([]float32, n)
	childW := make([]int32, n)
	for i, cell := range c.Cells {
		cw, ch := cell.Child.Size()
		childW[i] = cw
		sizes[i] = ch
		grows[i] = cell.Grow
	}
	starts, lengths := packMain(sizes, grows, c.Bounds.H, c.Gap, c.Justify)
	for i, cell := range c.Cells {
		align := cell.Align
		if align == AlignInherit {
			align = c.Cross
		}
		offX, w := crossPlace(childW[i], c.Bounds.W, align)
		rect := sdl.Rect{X: c.Bounds.X + offX, Y: c.Bounds.Y + starts[i], W: w, H: lengths[i]}
		cell.Child.SetRect(rect)
		cell.Child.Draw(ren, scale)
	}
}

// FillCol is a Col sized to the whole render output each frame. Design-space
// bounds = pixel output size / scale, so the layout adapts to a resized/tiled
// window: the footer stays pinned to the visible bottom instead of overflowing
// a short window, and the grow spacer only fills the real gap.
// Width is always designW (== pixelW/scale), so fixed-size children keep fitting
// horizontally while the content scales with DPI.

type FillCol struct {
	Col
}

func NewFillCol() *FillCol { return &FillCol{} }

func (f *FillCol) Draw(ren *sdl.Renderer, scale float32) {
	var pw, ph int32
	sdl.GetRenderOutputSize(ren, &pw, &ph)
	f.Col.SetRect(sdl.Rect{X: 0, Y: 0, W: int32(float32(pw) / scale), H: int32(float32(ph) / scale)})
	f.Col.Draw(ren, scale)
}

// Spacer is an invisible flexible gap: Size 0, it grows to eat leftover space.

type Spacer struct {
	rect sdl.Rect
}

func NewSpacer() *Spacer { return &Spacer{} }

func (s *Spacer) Size() (int32, int32)        { return 0, 0 }
func (s *Spacer) SetRect(r sdl.Rect)          { s.rect = r }
func (s *Spacer) Handle(sdl.Event)            {}
func (s *Spacer) Draw(*sdl.Renderer, float32) {}

// FixedSpacer is a rigid invisible gap: it occupies exactly W×H and never
// grows. Pair one with a grow spacer on the opposite side to balance an
// asymmetric sibling (e.g. an icon left of a centered button).
type FixedSpacer struct {
	W, H int32
}

func (s *FixedSpacer) Size() (int32, int32)        { return s.W, s.H }
func (s *FixedSpacer) SetRect(r sdl.Rect)          {}
func (s *FixedSpacer) Handle(sdl.Event)            {}
func (s *FixedSpacer) Draw(*sdl.Renderer, float32) {}
