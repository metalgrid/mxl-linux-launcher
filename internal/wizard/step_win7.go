package wizard

import (
	"context"
	"sync"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"

	"github.com/metalgrid/mxl-linux-launcher/pkg/uui"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
	"github.com/metalgrid/mxl-linux-launcher/internal/theme"
)

// Win7Step sets the prefix's Windows version to win7. Median XL black-screens
// without it, so the step auto-applies on entry and exposes an Apply button to
// retry on failure. The wine reg call runs off the UI thread; the goroutine
// posts its outcome to a Notify mailbox, and a main-thread retry snapshot
// preserves the rasterization-retry contract: a failed texture rebuild keeps
// the desired state armed so the next Body() retries it.
type Win7Step struct {
	uui.BaseStep

	ctx    context.Context
	app    *uui.App
	bodyF  *ttf.Font
	smallF *ttf.Font
	st     *SetupState
	cx, cy int32

	// mu guards the control fields below, read by CanAdvance, Progress and
	// Enter while an apply runs. Each outcome payload is Sent inside the same
	// critical section that updates control, so readers never see control
	// state inconsistent with the pending (or delivered) payload.
	mu      sync.Mutex
	applied bool
	errMsg  string
	active  bool
	frac    float32
	label   string

	// state carries each apply outcome (and the in-flight marker posted at
	// kickoff) from the apply goroutine to the main thread.
	state uui.Notify[win7State]

	// retry is the main-thread status snapshot armed by the latest drained
	// payload (or the in-flight kickoff). Each Body prefers a freshly drained
	// value over the retry snapshot; a failed rebuild re-arms the snapshot so
	// the next Body retries, and one successful rebuild disarms it. Main
	// thread only.
	retry      win7State
	retryArmed bool

	status *uui.Label
	apply  *uui.Button

	// rebuild rasterizes a status line into s.status. It defaults to
	// rebuildStatus (SDL); tests override it to exercise the retry lifecycle
	// without a renderer. Resolved and read on the main thread only.
	rebuild func(string, sdl.Color) error
}

// win7State is the status-line state for one apply transition: which status
// text/colour win7StatusText should render.
type win7State struct {
	applied bool
	errMsg  string
	active  bool
}

func NewWin7Step(ctx context.Context, app *uui.App, bodyF, smallF *ttf.Font, st *SetupState, cx, cy, cw int32) (*Win7Step, error) {
	s := &Win7Step{ctx: ctx, app: app, bodyF: bodyF, smallF: smallF, st: st, cx: cx, cy: cy}
	s.status = &uui.Label{X: cx, Y: cy}
	if err := s.rebuildStatus("Windows 7 not applied yet.", theme.Grey); err != nil {
		return nil, err
	}

	btn, err := uui.NewButton(app.Renderer, bodyF, "Apply", cx, cy+30, 100, 34)
	if err != nil {
		sdl.DestroyTexture(s.status.Tex) // free the status texture built above
		return nil, err
	}
	s.apply = btn
	s.apply.OnClick = func() { s.kickoff() }
	return s, nil
}

func (s *Win7Step) Title() string { return "Windows version" }
func (s *Win7Step) Hint() string {
	return "Setting the prefix to Windows 7 — required, or Median XL black-screens."
}

// kickoff starts the win7 reg write unless one is already in flight. The
// in-flight state is posted to the mailbox so the next Body() renders
// "Applying win7…".
func (s *Win7Step) kickoff() {
	s.mu.Lock()
	if s.active {
		s.mu.Unlock()
		return
	}
	s.active = true
	s.frac = 0
	s.label = "Applying win7…"
	s.errMsg = ""
	s.state.Send(win7State{applied: s.applied, active: true})
	s.mu.Unlock()

	prefix := s.st.WinePrefix
	go func() {
		err := launcher.SetWindowsVersion(s.ctx, prefix, "win7")
		s.finishApply(err)
	}()
}

// finishApply records the apply outcome in the control state and posts the
// matching status payload to the main thread, both under one lock. Called from
// the apply goroutine (and tests).
func (s *Win7Step) finishApply(err error) {
	s.mu.Lock()
	s.active = false
	s.frac = 0
	s.label = ""
	st := win7State{}
	if err != nil {
		s.applied = false
		s.errMsg = err.Error()
		st.errMsg = err.Error()
	} else {
		s.applied = true
		s.errMsg = ""
		st.applied = true
	}
	s.state.Send(st)
	s.mu.Unlock()
}

// win7StatusText is the status line/colour for the current win7 state. Pure so
// the four-way decision is unit-testable without a renderer.
func win7StatusText(applied, active bool, errMsg string) (string, sdl.Color) {
	switch {
	case errMsg != "":
		return "win7 failed: " + errMsg, theme.Red
	case applied:
		return "Windows 7 applied.", theme.Green
	case active:
		return "Applying win7…", theme.Grey
	default:
		return "Windows 7 not applied yet.", theme.Grey
	}
}

// rebuildStatus rasterizes text into a fresh status texture and swaps it in
// only on success, retaining the prior texture on failure. Main thread only: it
// allocates an SDL texture.
func (s *Win7Step) rebuildStatus(text string, col sdl.Color) error {
	tex, err := uui.TextTexture(s.app.Renderer, s.smallF, text, col)
	if err != nil {
		return err
	}
	if s.status.Tex != nil {
		sdl.DestroyTexture(s.status.Tex)
	}
	s.status.Tex = tex
	return nil
}

// syncStatus mirrors the latest apply state into the status texture. A
// freshly drained payload always wins over the armed retry snapshot; without
// one, an armed retry from a previously failed rebuild is attempted again. A
// failed rebuild leaves the snapshot armed — rebuildStatus retains the prior
// texture, so a failed attempt never blanks the line, and goroutine control
// state (applied/errMsg/...) is left untouched. A Send that lands mid-rebuild
// simply drains on the next Body. Main thread only.
func (s *Win7Step) syncStatus() {
	if st, ok := s.state.Drain(); ok {
		s.retry = st
		s.retryArmed = true
	}
	if !s.retryArmed {
		return
	}

	// rebuild defaults to the SDL rasterizer; tests override it to drive the
	// retry lifecycle without a renderer.
	rebuild := s.rebuild
	if rebuild == nil {
		rebuild = s.rebuildStatus
	}
	text, col := win7StatusText(s.retry.applied, s.retry.active, s.retry.errMsg)
	if err := rebuild(text, col); err != nil {
		return // keep retry armed so the next Body() retries once rasterizing succeeds
	}
	s.retryArmed = false
}

func (s *Win7Step) Enter() {
	s.mu.Lock()
	applied := s.applied
	active := s.active
	s.mu.Unlock()
	if !applied && !active {
		s.kickoff()
	}
}

func (s *Win7Step) Body() []uui.Widget {
	s.syncStatus()
	return []uui.Widget{s.status, s.apply}
}

func (s *Win7Step) CanAdvance() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.applied
}

func (s *Win7Step) Progress() (bool, float32, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active, s.frac, s.label
}
