package wizard

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"

	"github.com/metalgrid/mxl-linux-launcher/pkg/uui"

	"github.com/metalgrid/mxl-linux-launcher/internal/opguard"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
)

// PrefixStep is wizard step 2: pick or create the wine prefix.
//
// Two modes share one screen via a segmented control:
//   - "Create new"  : type/browse a path, then "Create prefix" runs
//     launcher.CreatePrefix in a goroutine.
//   - "Use existing": type/browse a path to an already-valid prefix.
//
// A StatusRow reflects IsValidPrefix live. Prefix creation runs off the UI
// thread; the goroutine posts its outcome to a Notify mailbox as ONE payload
// (result and error travel together), and SDL texture rebuilds (StatusRow
// value, error label) happen on the main thread in Body when it drains the
// outcome. The wizard blocks all input while Progress is active, so
// individual widgets need no per-widget disabling.
type PrefixStep struct {
	uui.BaseStep
	ctx    context.Context
	app    *uui.App
	smallF *ttf.Font
	st     *SetupState
	picker uui.FilePicker

	seg    *uui.Segmented // Index 0 = create, 1 = existing
	path   *uui.TextInput
	browse *uui.Button
	create *uui.Button // shown only in create mode
	status *uui.StatusRow
	errLbl *uui.Label // nil when there is no error to show

	ops opguard.Guard // registers the create op; aborted on wizard dismiss

	// runCreate initializes the prefix; nil uses launcher.CreatePrefix. Seam.
	runCreate func(ctx context.Context, path string) error

	lastCreateError string // latest applyErrLabel text; asserted by tests

	// createDone carries the create outcome from the goroutine to the main
	// thread: result and errMsg always travel together in one value, so a
	// drain never pairs a committed path with a stale error or vice versa.
	createDone uui.Notify[prefixResult]

	// mu guards the progress fields below, read by Progress while the create
	// runs. The completion payload is Sent inside the same critical section
	// that clears active, so !active implies the outcome is pending.
	mu     sync.Mutex
	active bool
	frac   float32
	label  string
}

// prefixResult is the outcome of one prefix creation run: on success (or a
// user cancel — the chosen path stays committed) result is set; on failure
// errMsg is set and result is empty.
type prefixResult struct {
	result string
	errMsg string
}

// defaultPrefixPath is the suggested location for a fresh prefix in create mode.
func defaultPrefixPath() string {
	return filepath.Join(os.Getenv("HOME"), ".local", "share", "mxl-launcher", "wine")
}

// NewPrefixStep builds step 2. Widgets are placed within the content area
// (top-left cx,cy; width cw; ~290px tall). Title()/Hint() are drawn by the
// wizard, not here.
func NewPrefixStep(ctx context.Context, app *uui.App, bodyF, smallF *ttf.Font, st *SetupState, picker uui.FilePicker, cx, cy, cw int32) (*PrefixStep, error) {
	r := app.Renderer
	mode := 1 // existing
	seed := st.WinePrefix
	if seed == "" {
		mode = 0 // create
		seed = defaultPrefixPath()
	}

	s := &PrefixStep{ctx: ctx, app: app, smallF: smallF, st: st, picker: picker}

	var err error
	if s.seg, err = uui.NewSegmented(r, bodyF, []string{"Create new", "Use existing"}, cx, cy, cw, 34); err != nil {
		return nil, err
	}
	s.seg.Index = mode
	s.seg.OnChange = s.onModeChange

	if s.path, err = uui.NewTextInput(app, r, bodyF, "Prefix path…", cx, cy+44, cw-104, 34); err != nil {
		return nil, err
	}
	s.path.Text = seed
	if err := s.path.RebuildTex(r); err != nil {
		s.path.Close()
		return nil, err
	}
	s.st.WinePrefix = seed
	s.path.OnChange = func(text string) {
		text = launcher.ExpandHome(text)
		s.st.WinePrefix = text
		s.revalidate()
	}

	if s.browse, err = uui.NewButton(r, bodyF, "Browse…", cx+cw-96, cy+44, 96, 34); err != nil {
		return nil, err
	}
	s.browse.OnClick = s.onBrowse

	if s.create, err = uui.NewButton(r, bodyF, "Create prefix", cx, cy+88, 150, 34); err != nil {
		return nil, err
	}
	s.create.OnClick = s.startCreate

	if s.status, err = uui.NewStatusRow(r, smallF, "Prefix:", displayPath(seed), prefixRowStatus(mode == 0, seed), cx, cy+140, cw); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *PrefixStep) Title() string { return "Wine prefix" }
func (s *PrefixStep) Hint() string  { return "Create a fresh prefix, or pick an existing one." }

// Enter re-validates from the current shared state (e.g. after navigating back
// from a later step that may have touched it).
func (s *PrefixStep) Enter() { s.revalidate() }

// CanAdvance gates Next: a valid-looking prefix must be selected.
func (s *PrefixStep) CanAdvance() bool { return launcher.IsValidPrefix(s.st.WinePrefix) }

// Body returns the live widget set and drains the goroutine's outcome
// payload. Any SDL texture rebuild (StatusRow update, error label) happens
// here on the main thread, never inside the create goroutine.
func (s *PrefixStep) Body() []uui.Widget {
	if res, ok := s.createDone.Drain(); ok {
		if res.result != "" {
			s.st.WinePrefix = res.result
		}
		s.revalidate()
		s.applyErrLabel(res.errMsg)
	}

	ws := []uui.Widget{s.seg, s.path, s.browse, s.status}
	if s.seg.Index == 0 { // create mode shows the action button
		ws = append(ws, s.create)
	}
	if s.errLbl != nil {
		ws = append(ws, s.errLbl)
	}
	return ws
}

// Progress reports the in-flight create action so the wizard can draw its bar
// and block navigation/input while it runs.
func (s *PrefixStep) Progress() (bool, float32, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active, s.frac, s.label
}

// onModeChange seeds the create-mode default when switching to "Create new"
// with an empty field, then re-validates. Existing mode leaves the field as-is.
func (s *PrefixStep) onModeChange(i int) {
	if i == 0 && s.path.Text == "" {
		s.path.Text = defaultPrefixPath()
		_ = s.path.RebuildTex(s.app.Renderer)
		s.st.WinePrefix = s.path.Text
	}
	s.revalidate()
}

// onBrowse opens the native directory chooser; all widget/texture/state
// updates run in the main-thread completion, never in the picker callback
// (which fires on an SDL thread).
func (s *PrefixStep) onBrowse() {
	s.picker.BrowseDirectory(s.ctx, "Select wine prefix", func(p string, err error) {
		if err != nil || p == "" {
			return // cancelled, no desktop, or SDL failure; leave the field as-is
		}
		p = launcher.ExpandHome(p)
		s.path.Text = p
		_ = s.path.RebuildTex(s.app.Renderer)
		s.st.WinePrefix = p
		s.revalidate()
	})
}

// startCreate spawns the goroutine that runs launcher.CreatePrefix. The
// goroutine posts its outcome to the createDone mailbox; the main thread
// rebuilds textures in Body when it drains the payload.
func (s *PrefixStep) startCreate() {
	s.mu.Lock()
	if s.active {
		s.mu.Unlock()
		return
	}
	path := launcher.ExpandHome(s.path.Text)
	if path == "" {
		s.mu.Unlock()
		return
	}
	if s.createMode() {
		// wineboot --init must never run inside a non-empty directory: the
		// registry it writes could mix with unrelated user data.
		if ok, reason := createPrefixTargetOK(path); !ok {
			s.mu.Unlock()
			s.applyErrLabel(reason)
			return
		}
	}
	opCtx, ok := s.ops.Begin(s.ctx)
	if !ok {
		s.mu.Unlock() // an operation is already running
		return
	}
	s.active = true
	s.frac = 0
	s.label = "Creating prefix…"
	s.mu.Unlock()
	s.applyErrLabel("") // clear any prior error immediately, on the main thread

	go func() {
		run := s.runCreate
		if run == nil {
			run = launcher.CreatePrefix
		}
		err := run(opCtx, path)
		s.ops.End()
		cancelled := opguard.AbortedByUser(opCtx)
		if cancelled {
			err = nil
		}
		s.mu.Lock()
		s.active = false
		s.frac = 1
		s.label = ""
		if cancelled {
			s.label = "Cancelled"
		}
		if !cancelled && err != nil {
			s.createDone.Send(prefixResult{errMsg: err.Error()})
		} else {
			s.createDone.Send(prefixResult{result: path})
		}
		s.mu.Unlock()
	}()
}

// Abort cancels a running prefix creation (wizard dismissed mid-flight).
func (s *PrefixStep) Abort() { s.ops.Abort() }

// revalidate refreshes the StatusRow from the current shared prefix. Always
// called on the main thread (OnChange, browse, Enter, Body outcome drain).
func (s *PrefixStep) revalidate() {
	if s.status == nil {
		return // renderer-less construction (tests): nothing to refresh
	}
	_ = s.status.Update(s.app.Renderer, s.smallF, displayPath(s.st.WinePrefix), prefixRowStatus(s.createMode(), s.st.WinePrefix)) // tolerate: prior value retained on failure
}

// applyErrLabel rebuilds (or clears) the create-error label and records the
// message for tests/renderer-less construction. Main thread only when the
// widgets exist: it allocates SDL textures.
func (s *PrefixStep) applyErrLabel(msg string) {
	s.lastCreateError = msg
	if s.status == nil || s.app == nil {
		return // renderer-less construction (tests): message recorded above
	}
	if s.errLbl != nil {
		if s.errLbl.Tex != nil {
			sdl.DestroyTexture(s.errLbl.Tex)
		}
		s.errLbl = nil
	}
	if msg == "" {
		return
	}
	// Position the error just under the status row.
	x := s.status.X
	y := s.status.Y + 28
	if lbl, err := uui.NewLabel(s.app.Renderer, s.smallF, msg,
		sdl.Color{R: 200, G: 70, B: 70, A: 255}, x, y); err == nil {
		s.errLbl = lbl
	}
}

// statusFor maps a prefix path to its validity Status.
func statusFor(p string) uui.Status {
	if p == "" {
		return uui.StatusUnknown
	}
	if launcher.IsValidPrefix(p) {
		return uui.StatusOK
	}
	return uui.StatusBad
}

// prefixRowStatus picks the StatusRow dot semantics for the current mode.
// Create mode must NOT judge targets by IsValidPrefix — a fresh install slot
// is supposed to be empty, and painting it red reads as an error. Existing
// mode keeps the strict validity check.
func prefixRowStatus(createMode bool, p string) uui.Status {
	if createMode {
		st, _ := createPrefixStatus(p)
		return st
	}
	return statusFor(p)
}

// displayPath returns the path to show, or a placeholder when none is set.
func displayPath(p string) string {
	if p == "" {
		return "(not set)"
	}
	return p
}

// createPrefixTargetOK reports whether running wineboot --init on path is
// safe: the target must be empty or not exist yet. Booting into a non-empty
// directory could scatter registry files through unrelated user data.
// reason (empty when ok) explains a rejection for inline display.
func createPrefixTargetOK(path string) (ok bool, reason string) {
	if path == "" {
		return false, "Choose a location for the new prefix."
	}
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return true, ""
	}
	if err != nil {
		return false, fmt.Sprintf("Cannot inspect %s: %v.", path, err)
	}
	if !info.IsDir() {
		return false, fmt.Sprintf("%s is a file, not a directory.", filepath.Base(path))
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return false, fmt.Sprintf("Cannot read %s: %v.", path, err)
	}
	if len(entries) > 0 {
		return false, "Directory is not empty — pick an empty folder."
	}
	return true, ""
}

// createPrefixStatus is the create-mode StatusRow presentation for a target:
// ready-to-create shows as OK with its own wording instead of IsValidPrefix's
// misleading "not found".
func createPrefixStatus(path string) (uui.Status, string) {
	if ok, _ := createPrefixTargetOK(path); ok {
		return uui.StatusOK, "Ready to create"
	}
	return uui.StatusBad, "Not suitable"
}

// createMode reports whether the segmented control is on "Create new".
func (s *PrefixStep) createMode() bool { return s.seg.Index == 0 }
