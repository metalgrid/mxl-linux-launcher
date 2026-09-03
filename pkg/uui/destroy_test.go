package uui

import (
	"testing"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// fakeTextures counts destroyTexture invocations instead of hitting SDL.
func fakeTextures(t *testing.T) *int {
	t.Helper()
	freed := 0
	old := destroyTexture
	destroyTexture = func(*sdl.Texture) { freed++ }
	t.Cleanup(func() { destroyTexture = old })
	return &freed
}

// lbl builds a Label as if it owned one texture.
func lbl() *Label { return &Label{Tex: &sdl.Texture{}} }

func TestDestroyReleasesOwnedLeafTextures(t *testing.T) {
	freed := fakeTextures(t)
	ws := []Widget{
		lbl(),
		&Button{Tex: &sdl.Texture{}, Icon: &sdl.Texture{}},
		&Checkbox{tex: &sdl.Texture{}},
		&Segmented{texs: []*sdl.Texture{{}, {}}},
		&ProgressBar{labelTex: &sdl.Texture{}, label: "x"},
		&StatusRow{label: &sdl.Texture{}, value: &sdl.Texture{}},
		&Card{Title: &sdl.Texture{}, Body: &sdl.Texture{}, Footer: &sdl.Texture{}},
		&TextInput{tex: &sdl.Texture{}},
		&AnimatedGIF{Frames: []*sdl.Texture{{}, {}}},
	}
	for _, w := range ws {
		Destroy(w)
	}
	if got := *freed; got != 15 {
		t.Fatalf("destroyed %d textures, want 15", got)
	}

	// References are nilled so late draws/redrops stay safe.
	for _, w := range []Widget{
		ws[0], // label
	} {
		if l := w.(*Label); l.Tex != nil {
			t.Error("Label.Tex not cleared")
		}
	}
	if b := ws[1].(*Button); b.Tex != nil || b.Icon != nil {
		t.Error("Button textures not cleared")
	}
	if s := ws[4].(*ProgressBar); s.labelTex != nil || s.label != "" {
		t.Error("ProgressBar label state not cleared")
	}
}

func TestDestroyRecursesContainers(t *testing.T) {
	freed := fakeTextures(t)

	row := NewRow().Add(lbl(), 0).Add(lbl(), 0)
	col := NewCol().Add(row, 0).Add(NewFillCol().Add(lbl(), 0), 0)
	Destroy(col)
	if got := *freed; got != 3 {
		t.Fatalf("container recursion freed %d, want 3", got)
	}

	popup := &Popup{Children: []Widget{lbl(), NewRow().Add(lbl(), 0)}}
	Destroy(popup)
	if got := *freed; got != 5 {
		t.Fatalf("popup teardown freed %d total, want 5", got)
	}
}

// The wizard's teardown walks the live widget set of EVERY step — steps hold
// all their widgets even while inactive — plus its own chrome.
type twoBodyStep struct {
	BaseStep
	bodies [][]Widget
}

func (s *twoBodyStep) Title() string    { return "t" }
func (s *twoBodyStep) Hint() string     { return "" }
func (s *twoBodyStep) Body() []Widget   { return s.bodies[0] }
func (s *twoBodyStep) Enter()           {}
func (s *twoBodyStep) CanAdvance() bool { return true }

func TestWizardTeardownWalksAllStepsAndChrome(t *testing.T) {
	freed := fakeTextures(t)

	stepBodies := [][]Widget{
		{lbl(), lbl()},
		{lbl()},
	}
	steps := []Step{
		&twoBodyStep{bodies: stepBodies[:1]},
		&twoBodyStep{bodies: stepBodies[1:]},
	}
	w := &Wizard{
		steps:    steps,
		back:     &Button{},
		next:     &Button{},
		cancel:   &Button{},
		progress: &ProgressBar{},
		titleTex: &sdl.Texture{},
		hintTex:  &sdl.Texture{},
	}
	// Active-step access via cur(); both steps' bodies must be visited.
	Destroy(w)
	// Chrome contributes only title+hint here (zero-value buttons/progress own
	// no textures); step bodies add 2+1 labels.
	if got := *freed; got != 5 {
		t.Fatalf("wizard teardown freed %d, want 5", got)
	}
	for i, body := range stepBodies {
		for j, wgt := range body {
			if wgt.(*Label).Tex != nil {
				t.Errorf("step %d body %d texture not cleared", i, j)
			}
		}
	}
}

func TestCloseModalDestroysAndClears(t *testing.T) {
	freed := fakeTextures(t)
	a := &App{modal: &Popup{Children: []Widget{lbl()}}}
	a.CloseModal()
	if a.modal != nil {
		t.Fatal("modal not cleared")
	}
	if got := *freed; got != 1 {
		t.Fatalf("freed %d on CloseModal, want 1", got)
	}

	// Closing with no modal open is a no-op (and must not panic).
	a.CloseModal()
}

// Destroy is safe on empty/nil input and twice on the same tree.
func TestDestroyIdempotent(t *testing.T) {
	freed := fakeTextures(t)
	Destroy(nil)

	l := lbl()
	row := NewRow().Add(l, 0)
	Destroy(row)
	Destroy(row) // second pass must not panic or double-free
	if got := *freed; got != 1 {
		t.Fatalf("double destroy freed %d, want exactly 1", got)
	}
	if l.Tex != nil {
		t.Error("texture reference survives teardown")
	}
}
