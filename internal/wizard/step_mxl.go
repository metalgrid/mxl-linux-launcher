package wizard

import (
	"context"
	"path/filepath"
	"sync"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"

	"github.com/metalgrid/mxl-linux-launcher/pkg/uui"

	"github.com/metalgrid/mxl-linux-launcher/internal/opguard"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
	"github.com/metalgrid/mxl-linux-launcher/internal/theme"
)

// MedianXLStep installs or updates Median XL. It is gated on a valid wine
// prefix and Diablo II install; until both are present it shows a single
// "complete the prior steps" line and offers no install action. Once ungated,
// Enter fetches the release manifest (~1s, synchronous) so the body can show
// the latest tag, and the Install/Update button runs InstallMXL on a goroutine
// with progress streamed to the wizard's progress bar under a mutex.
type MedianXLStep struct {
	uui.BaseStep
	ctx    context.Context
	app    *uui.App
	r      *sdl.Renderer
	bodyF  *ttf.Font
	smallF *ttf.Font
	st     *SetupState

	gatedLabel *uui.Label

	statusLabel *uui.Label
	statusText  string // text committed to the last successful texture; gates the rebuild
	statusErr   error  // last refreshStatusLabel rasterize failure; cleared on success
	installBtn  *uui.Button
	mirrorSeg   *uui.Segmented

	// rebuild rasterizes the status line into a texture, defaulting to the SDL
	// path; tests override it to exercise refreshStatusLabel's swap/retry
	// lifecycle without a renderer. Main thread only.
	rebuild func(text string) (*sdl.Texture, error)

	manifest *launcher.Manifest // latest release, fetched in Enter

	ops opguard.Guard // registers one install at a time; aborted on wizard dismiss

	mu       sync.Mutex // guards the fields below
	active   bool       // install goroutine in flight
	fetching bool       // manifest fetch goroutine in flight
	frac     float32    // doneFiles/totalFiles
	label    string     // current filename
	errMsg   string     // fetch or install error
}

func NewMedianXLStep(ctx context.Context, app *uui.App, bodyF, smallF *ttf.Font, st *SetupState, cx, cy, cw int32) (*MedianXLStep, error) {
	r := app.Renderer
	s := &MedianXLStep{ctx: ctx, app: app, r: r, bodyF: bodyF, smallF: smallF, st: st}

	gatedLbl, err := uui.NewLabel(r, smallF,
		"Complete the wine prefix and Diablo II steps first.",
		theme.Muted, cx, cy)
	if err != nil {
		return nil, err
	}
	s.gatedLabel = gatedLbl

	// statusLabel.Tex is (re)built lazily by refreshStatusLabel; start empty.
	statusLabel, err := uui.NewLabel(r, bodyF, "", sdl.Color{R: 200, G: 200, B: 200, A: 255}, cx, cy)
	if err != nil {
		return nil, err
	}
	s.statusLabel = statusLabel

	install, err := uui.NewButton(r, bodyF, "Install / Update", cx, cy+36, 150, 32)
	if err != nil {
		return nil, err
	}
	install.OnClick = func() { s.startInstall() }
	s.installBtn = install

	// Mirror selector: Auto tries every known-good mirror in order; picking one
	// pins it as preferred (still falls back to the others on failure).
	mirrorOpts := append([]string{"Auto"}, launcher.Mirrors...)
	seg, err := uui.NewSegmented(r, bodyF, mirrorOpts, cx, cy+76, cw, 30)
	if err != nil {
		return nil, err
	}
	seg.Index = 0
	for i, m := range mirrorOpts {
		if (i == 0 && st.PreferredMirror == "") || (i > 0 && m == st.PreferredMirror) {
			seg.Index = i
		}
	}
	seg.OnChange = func(i int) {
		if i == 0 {
			s.st.PreferredMirror = ""
		} else {
			s.st.PreferredMirror = mirrorOpts[i]
		}
	}
	s.mirrorSeg = seg

	return s, nil
}

func (s *MedianXLStep) Title() string { return "Median XL" }
func (s *MedianXLStep) Hint() string {
	return "Install or update Median XL. Requires a wine prefix and Diablo II first."
}

func (s *MedianXLStep) gated() bool {
	return !launcher.IsValidPrefix(s.st.WinePrefix) || !launcher.IsValidDiabloII(s.st.DiabloIIDir)
}

func (s *MedianXLStep) Body() []uui.Widget {
	if s.gated() {
		return []uui.Widget{s.gatedLabel}
	}
	// Keep the mod folder in sync even if Enter hasn't run yet, then refresh the
	// status texture on the main thread (live-read: refreshStatusLabel rebuilds
	// whenever the desired text changes).
	s.st.MedianXLDir = medianXLDirFor(s.st.DiabloIIDir)
	s.refreshStatusLabel()
	return []uui.Widget{s.statusLabel, s.mirrorSeg, s.installBtn}
}

// Enter runs whenever the step becomes active. When ungated it pins the mod
// folder and kicks off an ASYNC manifest fetch (see startFetch) so entering
// the step doesn't block the UI for ~1-3s.
func (s *MedianXLStep) Enter() {
	if s.gated() {
		return
	}
	s.st.MedianXLDir = medianXLDirFor(s.st.DiabloIIDir)
	s.startFetch()
}

// startFetch fetches the manifest on a goroutine. While in flight, Progress
// reports active ("Checking for updates…"), which both gives feedback and
// blocks input until the manifest is ready — so Install can't be clicked
// before there's something to install.
func (s *MedianXLStep) startFetch() {
	s.mu.Lock()
	if s.manifest != nil || s.fetching {
		s.mu.Unlock()
		return
	}
	s.fetching = true
	s.errMsg = ""
	s.mu.Unlock()
	go func() {
		m, err := launcher.FetchManifest(s.ctx, s.st.Channel)
		s.mu.Lock()
		s.fetching = false
		if err != nil {
			s.manifest = nil
			s.errMsg = err.Error()
		} else {
			s.manifest = m
			s.errMsg = ""
		}
		s.mu.Unlock()
	}()
}

func (s *MedianXLStep) CanAdvance() bool { return launcher.IsValidMedianXL(s.st.MedianXLDir) }

// Progress reports install activity to the wizard's progress bar. Mutex-guarded
// since the install goroutine writes these fields.
func (s *MedianXLStep) Progress() (bool, float32, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active {
		frac := s.frac
		if frac <= 0 {
			frac = float32(sdl.GetTicks()%1800) / 1800.0 // indeterminate until the first file completes
		}
		return true, frac, s.label
	}
	if s.fetching {
		return true, float32(sdl.GetTicks()%1800) / 1800.0, "Checking for updates…"
	}
	return false, 0, ""
}

// medianXLStatus is the snapshot of MedianXLStep state that drives the status
// line. desiredStatusText fills it under the step mutex so the render thread
// never reads manifest/version fields a fetch or install goroutine is writing.
type medianXLStatus struct {
	active    bool
	fetching  bool
	errMsg    string
	installed bool
	version   string
	latestTag string
}

// medianXLStatusText is the status line the user sees. While an install is in
// flight it always reads "Installing…" — even if Game.exe already verifies
// mid-download — so the user isn't told it's installed before it actually is.
func medianXLStatusText(s medianXLStatus) string {
	if s.active {
		return "Installing Median XL…"
	}
	if s.errMsg != "" {
		return "Error: " + s.errMsg
	}
	if s.fetching {
		return "Checking for updates…"
	}
	if s.installed {
		if s.version != "" {
			return "Median XL installed (" + s.version + ")"
		}
		return "Median XL installed"
	}
	if s.latestTag != "" {
		return "Median XL not installed (latest: " + s.latestTag + ")"
	}
	return "Median XL not installed"
}

// desiredStatusText snapshots the mutex-guarded fields (including the manifest
// pointer and the shared MXLVersion, both written by fetch/install goroutines)
// and renders the status line from the snapshot. MedianXLDir is main-thread
// only, so it is read outside the lock.
func (s *MedianXLStep) desiredStatusText() string {
	s.mu.Lock()
	st := medianXLStatus{
		active:   s.active,
		fetching: s.fetching,
		errMsg:   s.errMsg,
		version:  s.st.MXLVersion,
	}
	if s.manifest != nil {
		st.latestTag = s.manifest.Tag
	}
	s.mu.Unlock()
	st.installed = launcher.IsValidMedianXL(s.st.MedianXLDir)
	return medianXLStatusText(st)
}

// refreshStatusLabel rebuilds statusLabel.Tex on the main thread when the
// desired text has changed. The replacement is built before the old one is
// freed and statusText is committed only on success, so a rasterize failure
// leaves the prior label on screen and statusText stale — the next Body()
// retries once it succeeds. The last error is retained for observability.
// The goroutine never touches textures directly.
func (s *MedianXLStep) refreshStatusLabel() {
	want := s.desiredStatusText()
	if want == s.statusText {
		return
	}
	var tex *sdl.Texture
	var err error
	if s.rebuild != nil {
		tex, err = s.rebuild(want)
	} else {
		tex, err = uui.TextTexture(s.r, s.bodyF, want, sdl.Color{R: 200, G: 200, B: 200, A: 255})
	}
	if err != nil {
		s.statusErr = err
		return
	}
	s.statusErr = nil
	if s.statusLabel.Tex != nil {
		sdl.DestroyTexture(s.statusLabel.Tex)
	}
	s.statusLabel.Tex = tex
	s.statusText = want
}

// startInstall runs InstallMXL on a goroutine. The progress callback and the
// completion outcome are written under s.mu; the wizard reads them via
// Progress(), and the status line picks up the new state through Body's
// status refresh. The wizard blocks all input while Progress reports active,
// so the button can't be double-clicked.
func (s *MedianXLStep) startInstall() {
	s.mu.Lock()
	if s.active || s.fetching {
		s.mu.Unlock()
		return
	}
	m := s.manifest
	if m == nil {
		s.mu.Unlock()
		s.startFetch() // manifest not ready or last fetch failed: retry, don't silently do nothing
		return
	}
	opCtx, ok := s.ops.Begin(s.ctx)
	if !ok {
		return
	}
	s.active = true
	s.errMsg = ""
	s.mu.Unlock()

	dir := s.st.MedianXLDir
	preferred := s.st.PreferredMirror
	go func() {
		err := launcher.InstallMXL(opCtx, dir, m, preferred, func(doneFiles, totalFiles int, _, _ int64, curFile string) {
			frac := float32(0)
			if totalFiles > 0 {
				frac = float32(doneFiles) / float32(totalFiles)
			}
			s.mu.Lock()
			s.frac = frac
			s.label = curFile
			s.mu.Unlock()
		})
		if err == nil {
			// MXL ships only its own files; the base Diablo II MPQs must also be
			// in the median-xl folder or the game prompts for a disc. Copy them
			// from the base install (median-xl's parent). Indeterminate progress
			// while this runs.
			s.mu.Lock()
			s.frac = 0
			s.label = "Copying Diablo II game data…"
			s.mu.Unlock()
			err = launcher.CopyBaseMPQs(filepath.Dir(dir), dir)
		}
		s.ops.End() // also releases the derived context
		if cancelled := opguard.AbortedByUser(opCtx); cancelled {
			err = nil // dismissed by the user: not an install failure,
			// and the recorded version must not advance.
		} else if err == nil {
			s.mu.Lock()
			s.st.MXLVersion = m.Tag
			s.mu.Unlock()
		}
		s.mu.Lock()
		s.active = false
		s.frac = 0
		s.label = ""
		if err != nil {
			if !opguard.AbortedByUser(opCtx) {
				s.errMsg = err.Error()
			}
		}
		s.mu.Unlock()
	}()
}

// Abort cancels the running install (wizard dismissed mid-flight).
func (s *MedianXLStep) Abort() { s.ops.Abort() }
