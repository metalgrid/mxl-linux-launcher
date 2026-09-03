package uui

import (
	"testing"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// busyStep reports Progress active forever and lets tests observe body events.
type busyStep struct {
	BaseStep
	handled  *int
	progress bool
}

func (s *busyStep) Title() string                     { return "busy" }
func (s *busyStep) Hint() string                      { return "" }
func (s *busyStep) Body() []Widget                    { return []Widget{&recordingWidget{s.handled}} }
func (s *busyStep) CanAdvance() bool                  { return true }
func (s *busyStep) Progress() (bool, float32, string) { return s.progress, 0.4, "working" }

// recordingWidget counts every event it receives.
type recordingWidget struct {
	count *int
}

func (r *recordingWidget) Handle(e sdl.Event)          { *r.count++ }
func (r *recordingWidget) Draw(*sdl.Renderer, float32) {}

// newTestWizard builds a Wizard without SDL: zero-value Buttons handle input
// fine (their textures are only needed for Draw). Returns the wizard and the
// recorded [back, next, cancel] click counters.
func newTestWizard(t *testing.T, progress bool) (*Wizard, *[3]int) {
	t.Helper()
	handled := 0
	w := &Wizard{
		steps:  []Step{&busyStep{handled: &handled, progress: progress}},
		back:   &Button{},
		next:   &Button{},
		cancel: &Button{},
	}
	// Distinct rects: uui dispatches events to every widget and widgets
	// self-hit-test, so overlapping rects would each see every tap.
	for i, b := range []*Button{w.back, w.next, w.cancel} {
		b.Rect = sdl.Rect{X: int32(i * 200), W: 100, H: 40}
	}
	clicks := &[3]int{}
	w.back.OnClick = func() { clicks[0]++ }
	w.next.OnClick = func() { clicks[1]++ }
	w.cancel.OnClick = func() { clicks[2]++ }
	return w, clicks
}

func center(r sdl.Rect) (float32, float32) {
	return float32(r.X + r.W/2), float32(r.Y + r.H/2)
}

// tap sends a full press+release at a point in design space.
func tap(w *Wizard, x, y float32) {
	const left = uint8(1)
	w.Handle(mouseButtonEvent(sdl.EventMouseButtonDown, left, x, y))
	w.Handle(mouseButtonEvent(sdl.EventMouseButtonUp, left, x, y))
}

func TestWizardCancelStaysClickableDuringProgress(t *testing.T) {
	w, clicks := newTestWizard(t, true)

	x, y := center(w.cancel.Rect)
	tap(w, x, y)
	if clicks[2] != 1 {
		t.Fatalf("cancel ignored while progress runs: %v", clicks)
	}
	if *w.steps[0].(*busyStep).handled != 0 {
		t.Errorf("body received events mid-progress")
	}
}

func TestWizardBlocksBodyBackNextDuringProgress(t *testing.T) {
	w, clicks := newTestWizard(t, true)

	for _, b := range []*Button{w.back, w.next} {
		x, y := center(b.Rect)
		tap(w, x, y)
	}
	if clicks[0] != 0 || clicks[1] != 0 {
		t.Errorf("back/next clickable during progress: %v", clicks)
	}
	if *w.steps[0].(*busyStep).handled != 0 {
		t.Error("body clickable during progress")
	}
	nx, ny := center(w.next.Rect)
	if w.PointerAt(nx, ny) {
		t.Error("PointerAt reported next mid-progress")
	}
	cx, cy := center(w.cancel.Rect)
	if !w.PointerAt(cx, cy) {
		t.Error("PointerAt did not report cancel mid-progress")
	}
}

func TestWizardDispatchesWhenIdle(t *testing.T) {
	w, clicks := newTestWizard(t, false)

	for _, b := range []*Button{w.back, w.next, w.cancel} {
		x, y := center(b.Rect)
		tap(w, x, y)
	}
	if clicks[0] != 1 || clicks[1] != 1 || clicks[2] != 1 {
		t.Errorf("idle dispatch = %v, want one of each", clicks)
	}
}
