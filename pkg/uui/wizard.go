package uui

import (
	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"
)

// Step is one screen of the setup wizard. Steps own their input widgets (in
// Body) and expose what the wizard needs to gate navigation and show progress.
// Embed BaseStep to get no-op Enter/Progress defaults.
type Step interface {
	Title() string
	Hint() string
	Body() []Widget
	Enter() // called whenever the step becomes active
	CanAdvance() bool
	Progress() (active bool, frac float32, label string)
}

// BaseStep provides no-op Enter/Progress so concrete steps only implement what
// they need.
type BaseStep struct{}

func (BaseStep) Enter() {}
func (BaseStep) Progress() (bool, float32, string) {
	return false, 0, ""
}

// Wizard is a multi-step modal. It renders the active step's title/hint/body,
// a progress bar while that step runs an async action, and Back / Next|Finish /
// Cancel. While an action is in flight the body, Back and Next are blocked so
// a download or prefix creation can't be interrupted mid-state — but Cancel
// stays live, so a stalled operation is never a trap: dismissing invokes
// Closed, which owners use to cancel the operation (per-step Abort()).
type Wizard struct {
	app                   *App
	r                     *sdl.Renderer
	W, H                  int32
	Panel                 sdl.Rect
	titleF, bodyF, smallF *ttf.Font
	steps                 []Step
	index                 int
	back, next, cancel    *Button
	progress              *ProgressBar
	titleTex, hintTex     *sdl.Texture
	OnFinish              func() // last step's Next (labelled Finish)
	Closed                func() // Cancel
}

// NewWizard builds the modal. Step widgets should be placed by their
// constructors within the content area: x = Panel.X+24, y = Panel.Y+82,
// width = Panel.W-48.
func NewWizard(app *App, titleF, bodyF, smallF *ttf.Font,
	panelX, panelY, panelW, panelH int32, steps []Step) (*Wizard, error) {
	r := app.Renderer
	w := &Wizard{
		app: app, r: r, W: 900, H: 600,
		Panel:  sdl.Rect{X: panelX, Y: panelY, W: panelW, H: panelH},
		titleF: titleF, bodyF: bodyF, smallF: smallF,
		steps: steps,
	}
	var err error
	if w.back, err = NewButton(r, bodyF, "Back", panelX+24, panelY+panelH-44, 90, 34); err != nil {
		return nil, err
	}
	if w.next, err = NewButton(r, bodyF, "Next", panelX+panelW-220, panelY+panelH-44, 90, 34); err != nil {
		w.destroy()
		return nil, err
	}
	if w.cancel, err = NewButton(r, bodyF, "Cancel", panelX+panelW-110, panelY+panelH-44, 90, 34); err != nil {
		w.destroy()
		return nil, err
	}
	if w.progress, err = NewProgressBar(r, smallF, panelX+24, panelY+panelH-72, panelW-48, 18); err != nil {
		w.destroy()
		return nil, err
	}
	w.back.OnClick = w.goBack
	w.next.OnClick = w.goNext
	w.cancel.OnClick = func() {
		if w.Closed != nil {
			w.Closed()
		}
	}
	if len(steps) > 0 {
		steps[0].Enter()
	}
	if err := w.refresh(); err != nil {
		w.destroy()
		return nil, err
	}
	return w, nil
}

func (w *Wizard) cur() Step { return w.steps[w.index] }

// refresh rasterizes the current step's title/hint and relabels Next as Finish
// on the last step. All three textures are built before any prior one is freed,
// so a partial failure surfaces an error and leaves the previous frame's text
// in place; constructors roll back on the returned error.
func (w *Wizard) refresh() error {
	title, err := TextTexture(w.r, w.titleF, w.cur().Title(), sdl.Color{R: 210, G: 145, B: 72, A: 255})
	if err != nil {
		return err
	}
	hint, err := TextTexture(w.r, w.smallF, w.cur().Hint(), sdl.Color{R: 160, G: 160, B: 160, A: 255})
	if err != nil {
		sdl.DestroyTexture(title)
		return err
	}
	label := "Next"
	if w.index == len(w.steps)-1 {
		label = "Finish"
	}
	next, err := TextTexture(w.r, w.bodyF, label, sdl.Color{R: 210, G: 210, B: 210, A: 255})
	if err != nil {
		sdl.DestroyTexture(title)
		sdl.DestroyTexture(hint)
		return err
	}
	if w.titleTex != nil {
		sdl.DestroyTexture(w.titleTex)
	}
	w.titleTex = title
	if w.hintTex != nil {
		sdl.DestroyTexture(w.hintTex)
	}
	w.hintTex = hint
	if w.next.Tex != nil {
		sdl.DestroyTexture(w.next.Tex)
	}
	w.next.Tex = next
	return nil
}

// destroy frees every texture NewWizard allocates, for rollback when a later
// build step fails. Title/hint textures are nil until a successful refresh.
func (w *Wizard) destroy() {
	if w.titleTex != nil {
		sdl.DestroyTexture(w.titleTex)
		w.titleTex = nil
	}
	if w.hintTex != nil {
		sdl.DestroyTexture(w.hintTex)
		w.hintTex = nil
	}
	for _, b := range []*Button{w.back, w.next, w.cancel} {
		if b != nil && b.Tex != nil {
			sdl.DestroyTexture(b.Tex)
			b.Tex = nil
		}
	}
}

func (w *Wizard) goBack() {
	if w.index > 0 {
		w.index--
		_ = w.refresh() // tolerate: prior title/hint textures are retained on failure
		w.cur().Enter()
	}
}

func (w *Wizard) goNext() {
	if !w.cur().CanAdvance() {
		return
	}
	if w.index == len(w.steps)-1 {
		if w.OnFinish != nil {
			w.OnFinish()
		}
		return
	}
	w.index++
	_ = w.refresh() // tolerate: prior title/hint textures are retained on failure
	w.cur().Enter()
}

func (w *Wizard) PointerAt(x, y float32) bool {
	if w.cancel.PointerAt(x, y) {
		return true // reachable even while a step action runs (dismiss = escape)
	}
	if active, _, _ := w.cur().Progress(); active {
		return false
	}
	if PointerAtAny(w.cur().Body(), x, y) {
		return true
	}
	return w.back.PointerAt(x, y) || w.next.PointerAt(x, y)
}

func (w *Wizard) Handle(e sdl.Event) {
	// Cancel stays interactive during a running action: blocking every exit
	// turned any stall (dead mirror, hung wineboot) into a trap.
	w.cancel.Handle(e)
	if a, _, _ := w.cur().Progress(); a {
		return // action in flight; ignore everything else until it settles
	}
	for _, c := range w.cur().Body() {
		c.Handle(e)
	}
	w.back.Handle(e)
	w.next.Handle(e)
}

func (w *Wizard) Draw(r *sdl.Renderer, scale float32) {
	_ = setColor(r, sdl.Color{R: 0, G: 0, B: 0, A: 170})
	_ = fillRect(r, &sdl.Rect{X: 0, Y: 0, W: int32(float32(w.W) * scale), H: int32(float32(w.H) * scale)})

	panel := Phys(w.Panel.X, w.Panel.Y, w.Panel.W, w.Panel.H, scale)
	RoundRect(r, panel, 10, sdl.Color{R: 20, G: 20, B: 24, A: 245}, sdl.Color{R: 120, G: 120, B: 120, A: 90})

	if w.titleTex != nil {
		tw, th := texSize(w.titleTex)
		tx, ty := Pos(w.Panel.X+24, w.Panel.Y+18, scale)
		_ = copyTex(r, w.titleTex, nil, &sdl.Rect{X: tx, Y: ty, W: tw, H: th})
	}
	if w.hintTex != nil {
		hw, hh := texSize(w.hintTex)
		hx, hy := Pos(w.Panel.X+24, w.Panel.Y+50, scale)
		_ = copyTex(r, w.hintTex, nil, &sdl.Rect{X: hx, Y: hy, W: hw, H: hh})
	}

	for _, c := range w.cur().Body() {
		c.Draw(r, scale)
	}

	if a, frac, label := w.cur().Progress(); a {
		_ = w.progress.Set(r, frac, label) // tolerate: prior label retained on failure; stale label retries next frame
		w.progress.Draw(r, scale)
	}

	w.back.Draw(r, scale)
	w.next.Draw(r, scale)
	w.cancel.Draw(r, scale)
}
