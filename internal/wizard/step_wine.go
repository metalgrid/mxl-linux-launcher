package wizard

import (
	"context"
	"fmt"
	"sync"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"

	"github.com/metalgrid/mxl-linux-launcher/pkg/uui"

	"github.com/metalgrid/mxl-linux-launcher/internal/opguard"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
	"github.com/metalgrid/mxl-linux-launcher/internal/theme"
)

// WineVersionStep is the first wizard screen. It detects the wine build
// asynchronously on Enter (a wine --version probe can take seconds; running it
// on the event thread froze the whole launcher), shows the detected build while
// probing via an indeterminate progress bar, warns if it predates 11.10, and
// gates progress until a probe has completed. Re-entering re-probes so visiting
// the step picks up a freshly installed wine.
type WineVersionStep struct {
	uui.BaseStep

	ctx    context.Context
	app    *uui.App
	smallF *ttf.Font
	cx, cy int32

	// probe runs the detection; nil uses launcher.WineVersion. Test seam.
	probe func(ctx context.Context) (raw, parsed string, staging bool, err error)
	// makeTex rasterizes text; nil uses uui.TextTexture. Test seam.
	makeTex func(text string, col sdl.Color) (*sdl.Texture, error)

	ops opguard.Guard // registers the probe; aborted on wizard dismiss

	status *uui.Label
	warn   *uui.Label

	// result carries each finished probe from the probe goroutine to the main
	// thread as ONE value, so a drain never mixes fields from different
	// probes. Body drains it and keeps a main-thread copy below for
	// rebuildStatus.
	result uui.Notify[wineProbe]

	// mu guards ctrl only. ctrl is the control snapshot read by CanAdvance
	// and Progress before or independently of any Body drain. It is updated
	// in the same critical section as result.Send so readers never observe
	// control state torn or stale relative to the pending/delivered payload.
	mu   sync.Mutex
	ctrl wineControl

	// Main-thread-only view of the latest drained probe (consumed by
	// rebuildStatus); written in Body, never read by other goroutines.
	raw      string
	parsed   string
	staging  bool
	probeErr error
}

// wineProbe is the full outcome of one wine detection run.
type wineProbe struct {
	raw     string
	parsed  string
	staging bool
	err     error
}

// wineControl is the state that must stay visible to CanAdvance and the
// wizard's progress/event handling while probes run and complete, independent
// of payload drains.
type wineControl struct {
	probing bool  // probe goroutine in flight
	probed  bool  // any probe finished at least once
	err     error // latest probe error; nil when the last probe succeeded
}

func NewWineVersionStep(ctx context.Context, app *uui.App, bodyF, smallF *ttf.Font, st *SetupState, cx, cy, cw int32) (*WineVersionStep, error) {
	// No synchronous probe here: NewWizard immediately calls Enter() on this
	// step, which starts the async probe — construction previously probed too,
	// doubling an already UI-freezing wine --version call.
	return &WineVersionStep{ctx: ctx, app: app, smallF: smallF, cx: cx, cy: cy}, nil
}

func (s *WineVersionStep) Title() string { return "Wine" }
func (s *WineVersionStep) Hint() string {
	return fmt.Sprintf("Checking your wine version. Median XL is tested on wine %s and newer.", launcher.MinWineVersion)
}

// wineStatusLine is the status text/colour for the detected wine version.
// Pure so the err/ok decision is unit-testable without a renderer.
func wineStatusLine(raw string, err error) (string, sdl.Color) {
	if err != nil {
		return "wine not found: " + err.Error(), theme.Red
	}
	return "Detected: " + raw, theme.Grey
}

// wineWarnText is the low-version warning body (empty when none applies).
func wineWarnText(parsed string, err error) string {
	if err != nil || launcher.WineMeetsMinimum(parsed) {
		return ""
	}
	return fmt.Sprintf("Warning: wine older than %s — results are not guaranteed.", launcher.MinWineVersion)
}

// startProbe kicks one detection goroutine unless one is already in flight.
// Main thread only.
func (s *WineVersionStep) startProbe() {
	s.mu.Lock()
	if s.ctrl.probing {
		s.mu.Unlock()
		return
	}
	opCtx, ok := s.ops.Begin(s.ctx)
	if !ok {
		s.mu.Unlock()
		return
	}
	s.ctrl.probing = true
	s.mu.Unlock()

	go func() {
		raw, parsed, staging, err := s.runProbe(opCtx)
		s.ops.End()
		if opguard.AbortedByUser(opCtx) {
			return // wizard dismissed; nobody drains Body any more
		}
		s.setProbeResult(raw, parsed, staging, err)
	}()
}

// Abort cancels a running wine probe (wizard dismissed mid-flight).
func (s *WineVersionStep) Abort() { s.ops.Abort() }

func (s *WineVersionStep) runProbe(ctx context.Context) (string, string, bool, error) {
	if s.probe != nil {
		return s.probe(ctx)
	}
	return launcher.WineVersion(ctx)
}

// setProbeResult posts a finished probe to the main thread and updates the
// control snapshot in the same critical section, so CanAdvance never sees
// control state inconsistent with the pending (or already drained) payload.
// Called from the probe goroutine (and tests).
func (s *WineVersionStep) setProbeResult(raw, parsed string, staging bool, err error) {
	s.mu.Lock()
	s.ctrl = wineControl{probing: false, probed: true, err: err}
	s.result.Send(wineProbe{raw: raw, parsed: parsed, staging: staging, err: err})
	s.mu.Unlock()
}

// rebuildStatus rebuilds the status/warn textures from the stored result. The
// replacements are built before the old ones are freed so a rasterize failure
// leaves the previous frame's text in place. Main thread only.
func (s *WineVersionStep) rebuildStatus() {
	text, col := wineStatusLine(s.raw, s.probeErr)
	statusTex, err := s.rasterize(text, col)
	if err != nil {
		return // retained prior texture; retried next Body drain
	}

	var warnTex *sdl.Texture
	warnText := wineWarnText(s.parsed, s.probeErr)
	if warnText != "" {
		if warnTex, err = s.rasterize(warnText, theme.Amber); err != nil {
			sdl.DestroyTexture(statusTex)
			return
		}
	}

	if s.status == nil {
		s.status = &uui.Label{X: s.cx, Y: s.cy}
	}
	if s.status.Tex != nil {
		sdl.DestroyTexture(s.status.Tex)
	}
	s.status.Tex = statusTex

	switch {
	case warnTex != nil:
		if s.warn == nil {
			s.warn = &uui.Label{X: s.cx, Y: s.cy + 26}
		}
		if s.warn.Tex != nil {
			sdl.DestroyTexture(s.warn.Tex)
		}
		s.warn.Tex = warnTex
	case s.warn != nil && s.warn.Tex != nil:
		sdl.DestroyTexture(s.warn.Tex)
		s.warn = nil
	case s.warn != nil:
		s.warn = nil
	}
}

func (s *WineVersionStep) rasterize(text string, col sdl.Color) (*sdl.Texture, error) {
	if s.makeTex != nil {
		return s.makeTex(text, col)
	}
	return uui.TextTexture(s.app.Renderer, s.smallF, text, col)
}

// Enter restarts the async detection whenever the step becomes active.
func (s *WineVersionStep) Enter() { s.startProbe() }

// Body drains probe results and refreshes textures on the main thread.
func (s *WineVersionStep) Body() []uui.Widget {
	if res, ok := s.result.Drain(); ok {
		s.raw, s.parsed, s.staging, s.probeErr = res.raw, res.parsed, res.staging, res.err
		s.rebuildStatus()
	}
	if s.status == nil {
		return nil
	}
	out := []uui.Widget{s.status}
	if s.warn != nil {
		out = append(out, s.warn)
	}
	return out
}

// CanAdvance gates Next on wine being present AND detected — never guessed
// while a probe runs.
func (s *WineVersionStep) CanAdvance() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.ctrl.probing && s.ctrl.probed && s.ctrl.err == nil
}

// Progress reports active probing as an indeterminate sweep.
func (s *WineVersionStep) Progress() (bool, float32, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ctrl.probing {
		return false, 0, ""
	}
	return true, float32(sdl.GetTicks()%1800) / 1800.0, "Detecting wine…"
}
