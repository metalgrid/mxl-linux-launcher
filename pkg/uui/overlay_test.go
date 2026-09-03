package uui

import (
	"testing"
	"unsafe"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// --- harness ---------------------------------------------------------------

// trackable counts events and records destruction, like recordingWidget plus
// a Destroy marker for overlay-ownership assertions.
type trackable struct {
	count     *int
	destroyed *bool
}

func newTrackable() (*trackable, *int, *bool) {
	c, d := new(int), new(bool)
	return &trackable{count: c, destroyed: d}, c, d
}

func (t *trackable) Handle(e sdl.Event)          { *t.count++ }
func (t *trackable) Draw(*sdl.Renderer, float32) {}
func (t *trackable) Destroy()                    { *t.destroyed = true }

func keyEvent(sym sdl.Keycode) sdl.Event {
	var ev sdl.Event
	*(*sdl.KeyboardEvent)(unsafe.Pointer(&ev)) = sdl.KeyboardEvent{
		CommonEvent: sdl.CommonEvent{Type: sdl.EventKeyDown},
		Key:         sym,
	}
	return ev
}

// --- fitInto ---------------------------------------------------------------

func TestFitIntoKeepsMenuOnCanvas(t *testing.T) {
	const cw, ch = 900, 600
	cases := []struct {
		name         string
		x, y         int32
		wantX, wantY int32
	}{
		{"free space keeps anchor", 10, 10, 10, 10},
		{"right overflow shifts left", 880, 10, 760, 10},
		{"bottom overflow lifts up", 10, 590, 10, 528},
		{"corner clamps both", 895, 598, 760, 528},
		{"larger than canvas pins origin", -50, -50, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gx, gy := fitInto(c.x, c.y, 140, 72, cw, ch)
			if gx != c.wantX || gy != c.wantY {
				t.Errorf("fitInto(%d,%d) = (%d,%d), want (%d,%d)",
					c.x, c.y, gx, gy, c.wantX, c.wantY)
			}
		})
	}
}

// --- overlay stack routing -------------------------------------------------

func TestOverlaysBlockSceneAndTakePriority(t *testing.T) {
	a := &App{}
	sceneWidget, sceneCount, _ := newTrackable()
	scene := []Widget{sceneWidget}

	bottomEv, _, _ := newTrackable()
	topEv, topCount, _ := newTrackable()
	a.PushOverlay(bottomEv)
	a.PushOverlay(topEv)

	a.deliver(mouseButtonEvent(sdl.EventMouseButtonUp, 1, 5, 5), scene)

	if *topCount != 1 {
		t.Fatalf("top overlay got %d events, want 1", *topCount)
	}
	if *sceneCount != 0 {
		t.Error("scene received input while overlays are open")
	}
}

func TestPopOverlayDestroysOnlyTheTop(t *testing.T) {
	a := &App{}
	bottom, bottomCount, bottomGone := newTrackable()
	top, topCount, topGone := newTrackable()
	a.PushOverlay(bottom)
	a.PushOverlay(top)

	a.deliver(mouseButtonEvent(sdl.EventMouseButtonUp, 1, 5, 5), nil)
	if *topCount != 1 || *bottomCount != 0 {
		t.Fatal("top overlay was not the exclusive input target")
	}

	a.PopOverlay()
	if !*topGone || *bottomGone {
		t.Fatalf("pop destroyed wrong layer (top=%v bottom=%v)", *topGone, *bottomGone)
	}
	if len(a.overlays) != 1 || a.overlays[0] != Widget(bottom) {
		t.Fatal("stack tail missing after pop")
	}

	a.PopOverlay() // drains fully without panic
	if len(a.overlays) != 0 {
		t.Errorf("len = %d, want 0", len(a.overlays))
	}
	a.PopOverlay() // popping an empty stack is a no-op
}

// With no overlays the classic modal/scene rules still apply.
func TestNoOverlaysFallsThroughToModalThenScene(t *testing.T) {
	a := &App{}
	sceneEv, sceneCount, _ := newTrackable()
	scene := []Widget{sceneEv}

	modalWidget, modalCount, _ := newTrackable()
	a.modal = modalWidget
	a.deliver(mouseButtonEvent(sdl.EventMouseButtonUp, 1, 5, 5), scene)
	if *modalCount != 1 || *sceneCount != 0 {
		t.Fatalf("modal=%d scene=%d, want modal exclusive", *modalCount, *sceneCount)
	}

	a.modal = nil
	a.deliver(mouseButtonEvent(sdl.EventMouseButtonUp, 1, 5, 5), scene)
	if *sceneCount != 1 {
		t.Errorf("scene got %d, want 1", *sceneCount)
	}
}

// --- ContextMenu ------------------------------------------------------------

// menuHarness builds a two-item ContextMenu whose actions count into the
// returned [item1, item2, close] counters. layoutFn chooses the positioning
// entrypoint under test (auto or above) against shared seams.
func menuHarness(t *testing.T, layoutFn func(m *ContextMenu, entries []MenuItem) error,
	x, y, canvasW, canvasH int32) (*ContextMenu, *[3]int) {
	t.Helper()
	clicks := &[3]int{}
	entries := []MenuItem{
		{Label: "One", OnClick: func() { clicks[0]++ }},
		{Label: "Two", OnClick: func() { clicks[1]++ }},
	}
	closed := 0
	m := &ContextMenu{onClose: func() { closed++; clicks[2] = closed }}
	m.makeItem = func(string) (*Button, error) {
		return &Button{Tex: &sdl.Texture{}}, nil
	}
	m.measure = func(*sdl.Texture) (int32, int32) { return 140, 20 }
	if err := layoutFn(m, entries); err != nil {
		t.Fatalf("layout: %v", err)
	}
	return m, clicks
}

func autoLayout(x, y, cw, ch int32) func(*ContextMenu, []MenuItem) error {
	return func(m *ContextMenu, e []MenuItem) error {
		return m.layout(e, x, y, 2, cw, ch)
	}
}

func aboveLayout(x, y, cw, ch int32) func(*ContextMenu, []MenuItem) error {
	return func(m *ContextMenu, e []MenuItem) error {
		return m.layoutAbove(e, x, y, 2, cw, ch)
	}
}

func TestContextMenuGeometry(t *testing.T) {
	m, _ := menuHarness(t, autoLayout(10, 10, 900, 600), 10, 10, 900, 600)

	// Widest label 70 logical; min width 140 wins. Height = pad*2 + 2 rows.
	want := sdl.Rect{X: 10, Y: 10, W: ctxMinW, H: 2*ctxPad + 2*ctxItemH}
	if m.Rect != want {
		t.Fatalf("panel = %+v, want %+v", m.Rect, want)
	}
	for i, b := range m.items {
		wy := want.Y + ctxPad + ctxItemH*int32(i)
		wx := want.X + ctxPad
		ww := want.W - 2*ctxPad
		if b.Rect != (sdl.Rect{X: wx, Y: wy, W: ww, H: ctxItemH}) {
			t.Errorf("item %d rect = %+v", i, b.Rect)
		}
	}
}

// A menu opened near the bottom-right corner flips upward from the anchor and
// its x is clamped fully on-canvas.
func TestContextMenuClampsToCanvas(t *testing.T) {
	m, _ := menuHarness(t, autoLayout(895, 598, 900, 600), 895, 598, 900, 600)
	want := sdl.Rect{X: 900 - m.Rect.W, Y: 598 - m.Rect.H, W: m.Rect.W, H: m.Rect.H}
	if m.Rect != want {
		t.Fatalf("clamped panel = %+v, want %+v", m.Rect, want)
	}
}

func tapMenu(m *ContextMenu, x, y float32) {
	m.Handle(mouseButtonEvent(sdl.EventMouseButtonDown, 1, x, y))
	m.Handle(mouseButtonEvent(sdl.EventMouseButtonUp, 1, x, y))
}

// Item selection fires the action exactly once and closes the menu.
func TestContextMenuItemClick(t *testing.T) {
	m, clicks := menuHarness(t, autoLayout(10, 10, 900, 600), 10, 10, 900, 600)

	x := float32(m.items[0].Rect.X + m.items[0].Rect.W/2)
	y := float32(m.items[0].Rect.Y + ctxItemH/2)
	tapMenu(m, x, y)

	if clicks[0] != 1 || clicks[1] != 0 || clicks[2] != 1 {
		t.Fatalf("clicks=%v, want item0 once + one close", clicks)
	}
	tapMenu(m, x, y) // in prod the pop removes it from dispatch; here assert
	// what finish() itself guarantees: exactly one close.
	if clicks[2] != 1 {
		t.Errorf("close fired %d times, want exactly 1 (finish must latch)", clicks[2])
	}
}

// Clicking OUTSIDE the panel closes without firing any action.
func TestContextMenuOutsideClickCloses(t *testing.T) {
	m, clicks := menuHarness(t, autoLayout(100, 100, 900, 600), 100, 100, 900, 600)

	tapMenu(m, 50, 50) // outside (menu starts at 100,100)
	if clicks[2] != 1 || clicks[0] != 0 || clicks[1] != 0 {
		t.Fatalf("clicks=%v, want only close", clicks)
	}
}

// Escape closes without side effects. Presses inside arm buttons normally,
// so a press inside followed by release outside must NOT fire.
func TestContextMenuEscapeAndArmGuard(t *testing.T) {
	m, clicks := menuHarness(t, autoLayout(10, 10, 900, 600), 10, 10, 900, 600)

	bx := float32(m.items[0].Rect.X + m.items[0].Rect.W/2)
	by := float32(m.items[0].Rect.Y + ctxItemH/2)
	m.Handle(mouseButtonEvent(sdl.EventMouseButtonDown, 1, bx, by))   // press inside
	m.Handle(mouseButtonEvent(sdl.EventMouseButtonUp, 1, bx+500, by)) // release outside
	if clicks[0] != 0 || clicks[2] != 1 {
		t.Fatalf("leaked press fired outside: %v", clicks)
	}

	m.Handle(keyEvent(sdl.KeycodeEscape))
	if clicks[2] < 1 {
		t.Fatal("escape did not close")
	}
}

// Destroy releases every item's textures through the seam.
func TestContextMenuDestroy(t *testing.T) {
	freed := fakeTextures(t)
	m, _ := menuHarness(t, autoLayout(10, 10, 900, 600), 10, 10, 900, 600)

	Destroy(m)
	if got := *freed; got != 2 {
		t.Fatalf("destroyed %d textures, want 2 (one per item)", got)
	}
	if len(m.items) != 0 {
		t.Error("items not cleared")
	}
	Destroy(m) // idempotent
}

// An anchor near the bottom edge flips the menu to open UPWARD: its bottom
// edge sits at the anchor, so footer buttons get a menu that grows up instead
// of being clamped over the trigger.
func TestContextMenuFlipsUpNearBottomEdge(t *testing.T) {
	const (
		anchorX, anchorY int32 = 100, 590
		cw, ch           int32 = 900, 600
	)
	m, _ := menuHarness(t, autoLayout(anchorX, anchorY, cw, ch), anchorX, anchorY, cw, ch)

	wantBottom := anchorY
	gotBottom := m.Rect.Y + m.Rect.H
	if gotBottom != wantBottom {
		t.Fatalf("flipped menu bottom = %d, want %d (anchor)", gotBottom, wantBottom)
	}
	if m.Rect.Y < 0 || m.Rect.X < 0 {
		t.Fatalf("flipped menu off-canvas: %+v", m.Rect)
	}
}

// Explicit "open above" pins the menu's BOTTOM edge to the anchor — even when
// there'd technically be room below. Footer buttons get a stable popover
// regardless of item count.
func TestContextMenuAbovePinsBottomToAnchor(t *testing.T) {
	m, _ := menuHarness(t, aboveLayout(500, 300, 900, 600), 500, 300, 900, 600) // room below exists
	if m.Rect.Y+m.Rect.H != 300 {
		t.Fatalf("menu bottom = %d, want 300 (anchor)", m.Rect.Y+m.Rect.H)
	}
	if m.Rect.X != 500 {
		t.Errorf("x = %d, want anchored at 500 (then clamped)", m.Rect.X)
	}
}
