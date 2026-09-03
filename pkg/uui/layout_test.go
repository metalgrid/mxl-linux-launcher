package uui

import (
	"testing"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// fixed is a LayoutChild with an intrinsic size and a recorded rect.
type fixed struct {
	w, h int32
	rect sdl.Rect
}

func (f *fixed) Size() (int32, int32)        { return f.w, f.h }
func (f *fixed) SetRect(r sdl.Rect)          { f.rect = r }
func (f *fixed) Handle(sdl.Event)            {}
func (f *fixed) Draw(*sdl.Renderer, float32) {}

func TestPackMainFixedChildrenStackFromStart(t *testing.T) {
	starts, lengths := packMain([]int32{40, 60}, []float32{0, 0}, 200, 10, JustifyStart)
	want := []struct {
		start, length int32
	}{{0, 40}, {50, 60}}
	for i, w := range want {
		if starts[i] != w.start || lengths[i] != w.length {
			t.Fatalf("cell %d = (%d,%d), want (%d,%d)", i, starts[i], lengths[i], w.start, w.length)
		}
	}
}

func TestPackMainJustifyCentersLeftovers(t *testing.T) {
	cases := []struct {
		just      Justify
		wantStart int32
	}{
		{JustifyCenter, 45}, // free = 200-110 = 90; start = 45
		{JustifyEnd, 90},
		{JustifyStart, 0},
	}
	for _, c := range cases {
		starts, _ := packMain([]int32{50, 60}, []float32{0, 0}, 200, 0, c.just)
		if starts[0] != c.wantStart {
			t.Errorf("justify %d: first start = %d, want %d", c.just, starts[0], c.wantStart)
		}
	}
}

func TestPackMainSpaceBetweenDistributesFree(t *testing.T) {
	// Two fixed cells of 50 in 200 → free 100 split as one extra gap of 100.
	starts, _ := packMain([]int32{50, 50}, []float32{0, 0}, 200, 0, JustifySpaceBetween)
	if starts[0] != 0 || starts[1] != 150 {
		t.Fatalf("space-between starts = %v, want [0 150]", starts)
	}
}

func TestPackMainGrowersShareProportionalLeftover(t *testing.T) {
	// Fixed 100 + gaps 20 in a 320 span leaves 200 to split 1:3.
	_, lengths := packMain([]int32{100, 0, 0}, []float32{0, 1, 3}, 320, 10, JustifyStart)
	if lengths[1] != 50 || lengths[2] != 150 {
		t.Fatalf("grow lengths = %v, want growers 50/150", lengths)
	}
	if lengths[0] != 100 {
		t.Fatalf("fixed child resized to %d", lengths[0])
	}
}

func TestPackMainOverflowClampsNoNegativeRects(t *testing.T) {
	// Children wider than the container must not produce negative offsets or
	// inflated lengths — leftover clamps at zero.
	starts, lengths := packMain([]int32{150, 150}, []float32{0, 0}, 200, 10, JustifyEnd)
	for i := range starts {
		if starts[i] < 0 || lengths[i] <= 0 {
			t.Fatalf("overflow layout cell %d = (%d,%d)", i, starts[i], lengths[i])
		}
	}
}

func TestCrossPlaceAlignments(t *testing.T) {
	cases := []struct {
		align          Align
		wantOff, wantL int32
	}{
		{AlignFill, 0, 100},
		{AlignStart, 0, 30},
		{AlignEnd, 70, 30},
		{AlignCenter, 35, 30},
		{AlignInherit, 35, 30}, // zero value falls through to center semantics
	}
	for _, c := range cases {
		off, l := crossPlace(30, 100, c.align)
		if off != c.wantOff || l != c.wantL {
			t.Errorf("crossPlace(%v) = (%d,%d), want (%d,%d)",
				c.align, off, l, c.wantOff, c.wantL)
		}
	}
}

// An integrated Row pass assigns each child the rect the engine computed.
func TestRowDrawAssignsChildRects(t *testing.T) {
	row := NewRow()
	a, b := &fixed{w: 40, h: 20}, &fixed{w: 60, h: 10}
	row.Bounds = sdl.Rect{X: 5, Y: 7, W: 200, H: 30}
	row.Gap = 4
	row.Add(a, 0).Add(b, 0)

	row.Draw(nil, 1) // no renderer needed: children only get SetRect

	if a.rect != (sdl.Rect{X: 5, Y: 12, W: 40, H: 20}) { // centered in H=30
		t.Errorf("a rect = %+v", a.rect)
	}
	if b.rect.X != 49 { // 5+40+4
		t.Errorf("b x = %d, want 49", b.rect.X)
	}
}

func TestColDrawAssignsChildRects(t *testing.T) {
	col := NewCol()
	a, b := &fixed{w: 40, h: 20}, &fixed{w: 60, h: 10}
	col.Bounds = sdl.Rect{X: 0, Y: 0, W: 100, H: 64}
	col.Gap = 4
	col.Add(a, 0).Add(b, 0)

	col.Draw(nil, 1)

	// NewCol's default cross alignment is AlignFill: full container width.
	if a.rect != (sdl.Rect{X: 0, Y: 0, W: 100, H: 20}) {
		t.Errorf("a rect = %+v", a.rect)
	}
	if b.rect.Y != 24 { // 0+20+4
		t.Errorf("b y = %d, want 24", b.rect.Y)
	}
}

// A non-fill cross alignment keeps each child's intrinsic width.
func TestColCrossAlignmentStartKeepsIntrinsicWidth(t *testing.T) {
	col := NewCol()
	child := &fixed{w: 40, h: 10}
	col.Bounds = sdl.Rect{X: 3, Y: 5, W: 100, H: 30}
	col.Cross = AlignEnd
	col.Add(child, 0)

	col.Draw(nil, 1)
	if child.rect != (sdl.Rect{X: 63, Y: 5, W: 40, H: 10}) { // 100-40 wide offset + x
		t.Errorf("child rect = %+v", child.rect)
	}
}

// Sizes reports aggregate content metrics used by parent stacks.
func TestLayoutSizeAggregates(t *testing.T) {
	row := NewRow().Add(&fixed{w: 30, h: 12}, 0).Add(&fixed{w: 20, h: 40}, 0)
	row.Gap = 6
	w, h := row.Size()
	if w != 56 || h != 40 { // 30+6+20 wide; tallest child high
		t.Fatalf("row.Size() = (%d,%d), want (56,40)", w, h)
	}

	col := NewCol().Add(&fixed{w: 30, h: 12}, 0).Add(&fixed{w: 20, h: 40}, 0)
	col.Gap = 6
	w, h = col.Size()
	if w != 30 || h != 58 { // widest child; 12+6+40 tall
		t.Fatalf("col.Size() = (%d,%d), want (30,58)", w, h)
	}
}

// Footer pattern: a centered group [scroll][gap][buttonColumn][gap][pad]
// where pad = scroll width. The trailing pad absorbs the scroll's left mass
// so the BUTTON (not the group) centers exactly in the window, and the
// scroll stays fixed relative to the button regardless of version text.
func TestFooterGroupCentersButtonExactly(t *testing.T) {
	row := NewRow()
	row.Bounds = sdl.Rect{W: 1200}
	row.Gap = 12
	row.Justify = JustifyCenter

	scroll := &fixed{w: 34, h: 34}
	cluster := &fixed{w: 300, h: 90}
	pad := &FixedSpacer{W: 34} // = scroll width
	row.Add(scroll, 0).Add(cluster, 0).Add(pad, 0)

	row.Draw(nil, 1)

	buttonCenter := cluster.rect.X + 150
	if buttonCenter != 600 {
		t.Fatalf("button center = %d, want 600 (exact window center)", buttonCenter)
	}
	scrollRight := scroll.rect.X + 34
	if scrollRight != cluster.rect.X-12 {
		t.Errorf("scroll right = %d, want 12px gap before cluster (%d)", scrollRight, cluster.rect.X-12)
	}
	if w, h := pad.Size(); w != 34 || h != 0 {
		t.Errorf("pad Size = (%d,%d), want (34,0)", w, h)
	}
}
