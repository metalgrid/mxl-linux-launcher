package wizard

import (
	"context"
	"sync"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"

	"github.com/metalgrid/mxl-linux-launcher/pkg/uui"

	"github.com/metalgrid/mxl-linux-launcher/internal/opguard"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
	"github.com/metalgrid/mxl-linux-launcher/internal/theme"
)

// DiabloIIStep locates the Diablo II install by typed path, Browse dialog, or
// Rescan of the wine prefix registry. A live StatusRow reflects
// IsValidDiabloII on every change; a valid path is committed to SetupState
// (and seeds the conventional Median XL folder).
type DiabloIIStep struct {
	uui.BaseStep
	ctx    context.Context
	app    *uui.App
	r      *sdl.Renderer
	bodyF  *ttf.Font
	smallF *ttf.Font
	st     *SetupState
	picker uui.FilePicker

	input      *uui.TextInput
	browse     *uui.Button
	status     *uui.StatusRow
	help       *uui.Label
	blizzBtn   *uui.Button
	runInstBtn *uui.Button // run a downloaded installer inside the configured prefix
	rescanBtn  *uui.Button
	errLbl     *uui.Label // installer error, nil when none

	// findD2 locates the install; nil uses launcher.FindDiabloII. Test seam.
	findD2 func(ctx context.Context, prefix string) (string, error)

	ops opguard.Guard // registers the installer / rescan op; aborted on wizard dismiss

	// installDone and scanDone carry the two independent completions from
	// their goroutines to the main thread as separate mailboxes — latest-wins
	// coalescing must never merge the two signals. Body always drains
	// installDone first: a finished installer triggers the auto-rescan whose
	// result must land after any stale scan payload is applied. When the
	// installer finishes while a scan is still in flight, that scan's pending
	// result predates the install, so the auto-rescan intent is parked in
	// rescanPending and honored once the stale payload has drained.
	installDone uui.Notify[installResult]
	scanDone    uui.Notify[scanResult]

	// rescanPending records that an installer completion could not start the
	// required post-install scan because an earlier scan was still in flight.
	// Body consumes it right after that scan's stale payload is applied,
	// preserving the ordering: installer completion, stale scan payload, then
	// the post-install rescan. Main thread only.
	rescanPending bool

	// mu guards the control fields below, read by Progress while an installer
	// or scan runs. Each completion payload is Sent inside the same critical
	// section that clears its in-flight flag, so Progress settling implies the
	// payload is pending.
	mu       sync.Mutex
	active   bool // installer goroutine in flight
	scanning bool // FindDiabloII probe in flight (rescan or post-install)
	label    string
}

// installResult is the outcome of one installer run (empty errMsg on success).
type installResult struct {
	errMsg string
}

// scanResult is the outcome of one Diablo II registry scan (empty foundPath
// when nothing was located).
type scanResult struct {
	foundPath string
}

// NewDiabloIIStep builds the widgets once; Body returns stable references, so
// no per-frame allocation.
func NewDiabloIIStep(ctx context.Context, app *uui.App, bodyF, smallF *ttf.Font, st *SetupState, picker uui.FilePicker, cx, cy, cw int32) (*DiabloIIStep, error) {
	r := app.Renderer
	s := &DiabloIIStep{ctx: ctx, app: app, r: r, bodyF: bodyF, smallF: smallF, st: st, picker: picker}

	input, err := uui.NewTextInput(app, r, bodyF, "Select Diablo II folder…", cx, cy, cw-104, 32)
	if err != nil {
		return nil, err
	}
	input.Text = st.DiabloIIDir
	if err := input.RebuildTex(r); err != nil {
		input.Close()
		return nil, err
	}
	s.input = input

	browse, err := uui.NewButton(r, bodyF, "Browse…", cx+cw-96, cy, 96, 32)
	if err != nil {
		return nil, err
	}
	s.browse = browse

	initSt := uui.StatusBad
	if launcher.IsValidDiabloII(st.DiabloIIDir) {
		initSt = uui.StatusOK
	}
	status, err := uui.NewStatusRow(r, smallF, "Status", d2StatusValue(initSt), initSt, cx, cy+40, cw)
	if err != nil {
		return nil, err
	}
	s.status = status

	help, err := uui.NewLabel(r, smallF,
		"Don't have Diablo II? Download the classic game + Lord of Destruction from Blizzard:",
		theme.Muted, cx, cy+76)
	if err != nil {
		return nil, err
	}
	s.help = help

	blizz, err := uui.NewButton(r, bodyF, "Blizzard download", cx, cy+100, 170, 32)
	if err != nil {
		return nil, err
	}
	blizz.OnClick = func() { launcher.OpenURL(s.ctx, "https://support.blizzard.com/en/help/article/13867") }
	s.blizzBtn = blizz

	runInst, err := uui.NewButton(r, bodyF, "Run installer…", cx+174, cy+100, 150, 32)
	if err != nil {
		return nil, err
	}
	runInst.OnClick = s.runInstaller
	s.runInstBtn = runInst

	rescan, err := uui.NewButton(r, bodyF, "Rescan", cx+328, cy+100, 110, 32)
	if err != nil {
		return nil, err
	}
	rescan.OnClick = s.startRescan
	s.rescanBtn = rescan

	// Live revalidation as the user types, and after a Browse pick. The browse
	// result lands in the main-thread completion, where textures are rebuilt.
	input.OnChange = func(string) { s.revalidate() }
	browse.OnClick = func() {
		s.picker.BrowseDirectory(s.ctx, "Select Diablo II folder", func(p string, err error) {
			if err != nil || p == "" {
				return // cancelled or picker unavailable
			}
			input.Text = p
			_ = input.RebuildTex(r)
			s.revalidate()
		})
	}

	return s, nil
}

func (s *DiabloIIStep) Title() string { return "Diablo II" }
func (s *DiabloIIStep) Hint() string {
	return "Locate your Diablo II install, or download it from Blizzard."
}

func (s *DiabloIIStep) Body() []uui.Widget {
	// Drain goroutine signals on the main thread, installer mailbox FIRST (it
	// kicks the auto-rescan), then the scan mailbox. All texture work happens
	// here.
	if inst, ok := s.installDone.Drain(); ok {
		// Installer finished: look for what it installed inside the prefix —
		// asynchronously; registry probes can take seconds.
		s.applyErrLabel(inst.errMsg)
		s.kickPostInstallRescan()
	}
	if scan, ok := s.scanDone.Drain(); ok {
		if scan.foundPath != "" {
			s.input.Text = scan.foundPath
			if s.r != nil { // no renderer (tests): plain-state assertions only
				_ = s.input.RebuildTex(s.r)
			}
		}
		s.revalidate()
		if s.rescanPending {
			// The drained payload predates an install that finished mid-scan;
			// run the retained post-install rescan now that the stale value
			// has landed.
			s.rescanPending = false
			s.startRescan()
		}
	}
	ws := []uui.Widget{s.input, s.browse, s.status, s.help, s.blizzBtn, s.runInstBtn, s.rescanBtn}
	if s.errLbl != nil {
		ws = append(ws, s.errLbl)
	}
	return ws
}

// Progress reports installer activity as an indeterminate sweep so the wizard
// shows a working bar while the installer GUI runs.
func (s *DiabloIIStep) Progress() (bool, float32, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case !s.active && !s.scanning:
		return false, 0, ""
	case s.scanning:
		return true, float32(sdl.GetTicks()%1800) / 1800.0, "Scanning for Diablo II…"
	default:
		return true, float32(sdl.GetTicks()%1800) / 1800.0, s.label
	}
}

// kickPostInstallRescan starts the registry scan that must follow an
// installer completion, so the fresh install is located without a manual
// Rescan. When an earlier scan is still in flight, its pending result
// predates the install and a new scan cannot start; the intent is parked in
// rescanPending (consumed by Body after that scan's payload drains) —
// dropping it here would lose the post-install scan entirely. Main thread
// only.
func (s *DiabloIIStep) kickPostInstallRescan() {
	s.mu.Lock()
	scanning := s.scanning
	s.mu.Unlock()
	if scanning {
		s.rescanPending = true
		return
	}
	// Not scanning: start at once. A no-op inside startRescan while a newer
	// installer runs is fine — that installer's own completion rescans.
	s.startRescan()
}

// startRescan probes the configured prefix for a Diablo II install on a
// goroutine; the result lands via the scanDone mailbox in Body. No-op while
// anything is already running so double-clicks don't stack scans. Main thread
// only.
func (s *DiabloIIStep) startRescan() {
	s.mu.Lock()
	if s.active || s.scanning {
		s.mu.Unlock()
		return
	}
	s.scanning = true
	s.mu.Unlock()

	go func() {
		find := s.findD2
		if find == nil {
			find = launcher.FindDiabloII
		}
		p, e := find(s.ctx, s.st.WinePrefix)
		s.mu.Lock()
		s.scanning = false
		if e != nil || p == "" {
			p = ""
		}
		s.scanDone.Send(scanResult{foundPath: p})
		s.mu.Unlock()
	}()
}

// runInstaller lets the user pick a downloaded Diablo II installer .exe
// and runs it inside the configured prefix (with its GUI visible) so the
// install lands where Rescan will find it. The installer is started only in
// the file picker's main-thread completion — never before the selection
// arrives — so no install begins on a cancelled/missing pick.
func (s *DiabloIIStep) runInstaller() {
	s.picker.BrowseFile(s.ctx, "Select Diablo II installer (.exe)", func(exe string, err error) {
		if err != nil || exe == "" {
			return // cancelled or picker unavailable
		}
		s.startInstall(exe)
	})
}

// startInstall spawns the goroutine that runs the installer inside the prefix.
// The goroutine posts its outcome to the installDone mailbox; the main thread
// rebuilds textures in Body when it drains the payload.
func (s *DiabloIIStep) startInstall(exe string) {
	s.mu.Lock()
	if s.active {
		s.mu.Unlock()
		return
	}
	s.active = true
	s.label = "Installing Diablo II…"
	s.mu.Unlock()
	s.applyErrLabel("")

	opCtx, ok := s.ops.Begin(s.ctx)
	if !ok {
		return // another op running
	}
	go func() {
		e := launcher.RunInPrefix(opCtx, s.st.WinePrefix, exe)
		s.ops.End()
		if opguard.AbortedByUser(opCtx) {
			return // wizard dismissed; nothing left to report into
		}
		res := installResult{}
		if e != nil {
			res.errMsg = e.Error()
		}
		s.mu.Lock()
		s.active = false
		s.installDone.Send(res)
		s.mu.Unlock()
	}()
}

// Abort cancels the running installer/rescan (wizard dismissed mid-flight).
func (s *DiabloIIStep) Abort() { s.ops.Abort() }

// applyErrLabel rebuilds (or clears) the installer-error label. Main thread
// only: it allocates an SDL texture.
func (s *DiabloIIStep) applyErrLabel(msg string) {
	if s.errLbl != nil {
		if s.errLbl.Tex != nil {
			sdl.DestroyTexture(s.errLbl.Tex)
		}
		s.errLbl = nil
	}
	if msg == "" {
		return
	}
	x := s.runInstBtn.Rect.X
	y := s.runInstBtn.Rect.Y + s.runInstBtn.Rect.H + 8
	if lbl, err := uui.NewLabel(s.r, s.smallF, msg, sdl.Color{R: 200, G: 70, B: 70, A: 255}, x, y); err == nil {
		s.errLbl = lbl
	}
}

// Enter syncs the field to the stored path and refreshes the status dot. Called
// whenever the step becomes active (initial show and every Back/Next onto it).
func (s *DiabloIIStep) Enter() {
	s.input.Text = s.st.DiabloIIDir
	_ = s.input.RebuildTex(s.r)
	s.revalidate()
}

func (s *DiabloIIStep) CanAdvance() bool { return launcher.IsValidDiabloII(s.st.DiabloIIDir) }

// applyValidation synchronizes SetupState with the given path and returns the
// StatusRow status for it. DiabloIIDir always tracks the current input so that
// CanAdvance — which re-validates that field — rejects a path edited from valid
// to invalid. MedianXLDir is derived only while the path is a valid install and
// cleared otherwise, so a stale folder cannot survive an invalid edit.
func (s *DiabloIIStep) applyValidation(path string) uui.Status {
	path = launcher.ExpandHome(path)
	s.st.DiabloIIDir = path
	if launcher.IsValidDiabloII(path) {
		s.st.MedianXLDir = medianXLDirFor(path)
		return uui.StatusOK
	}
	s.st.MedianXLDir = ""
	return uui.StatusBad
}

// revalidate updates the StatusRow from the current input and commits the
// matching state to SetupState via applyValidation.
func (s *DiabloIIStep) revalidate() {
	st := s.applyValidation(s.input.Text)
	if s.status == nil {
		return // renderer-less construction (tests): state already committed
	}
	_ = s.status.Update(s.r, s.smallF, d2StatusValue(st), st) // tolerate: prior value retained on failure
}

// d2StatusValue is the human label under the StatusRow dot.
func d2StatusValue(s uui.Status) string {
	switch s {
	case uui.StatusOK:
		return "Valid"
	case uui.StatusBad:
		return "Not found"
	default:
		return "Not checked"
	}
}
