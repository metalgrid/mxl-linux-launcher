package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"

	"github.com/metalgrid/mxl-linux-launcher/pkg/uui"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
	"github.com/metalgrid/mxl-linux-launcher/internal/opguard"
	"github.com/metalgrid/mxl-linux-launcher/internal/theme"
)

// mxlUpdateDialog is the main-view companion of the UPDATE button state: it
// installs the selected channel over the existing median-xl folder with a
// visible progress bar, then records the new version and dismisses into PLAY.
// Closing mid-run is allowed and cancels the operation (opguard semantics).
type mxlUpdateDialog struct {
	ctx            context.Context
	app            *uui.App
	r              *sdl.Renderer
	cfg            *launcher.Config
	mxlDir         string
	cachedManifest *launcher.Manifest // vl's resolved channel offer; may be nil

	titleF, bodyF, smallF *ttf.Font
	W, H                  int32
	Panel                 sdl.Rect
	titleTex              *sdl.Texture
	progress              *uui.ProgressBar
	closeBtn              *uui.Button

	statusText string
	statusTex  *sdl.Texture

	ops    opguard.Guard
	onDone func() // main view refresh hook (version label etc.)

	mu     sync.Mutex
	active bool
	frac   float32
	label  string
	errMsg string
	done   bool
	tag    string // manifest tag the worker resolved; drives the "Updated to …" line
}

// openMXLUpdate starts the channel-update flow for the installed mod using the
// resolved channel manifest behind vl. The hook runs after a successful save
// so widgets mirroring config refresh while the dialog closes.
func openMXLUpdate(ctx context.Context, app *uui.App, cfg *launcher.Config,
	vl *modVersionLabel, titleF, bodyF, smallF *ttf.Font, onDone func()) error {
	if !launcher.IsValidMedianXL(cfg.MedianXLDir) {
		return fmt.Errorf("update: no median-xl install at %s", cfg.MedianXLDir)
	}
	r := app.Renderer
	const pw, ph = int32(520), int32(220)
	px := (designW - pw) / 2
	py := (designH - ph) / 2

	d := &mxlUpdateDialog{
		ctx: ctx, app: app, r: r, cfg: cfg, mxlDir: cfg.MedianXLDir,
		W: designW, H: designH,
		Panel:  sdl.Rect{X: px, Y: py, W: pw, H: ph},
		titleF: titleF, bodyF: bodyF, smallF: smallF,
		statusText: "Preparing…",
		onDone:     onDone,
	}
	var err error
	d.titleTex, err = uui.TextTexture(r, d.titleF, "Median XL Update", theme.Amber)
	if err != nil {
		return fmt.Errorf("update title texture: %w", err)
	}
	d.progress, err = uui.NewProgressBar(r, d.smallF, px+24, py+96, pw-48, 18)
	if err != nil {
		sdl.DestroyTexture(d.titleTex)
		return fmt.Errorf("update progress bar: %w", err)
	}
	closeBtn, err := uui.NewButton(r, d.bodyF, "Close", px+pw-110, py+ph-48, 90, 34)
	if err != nil {
		sdl.DestroyTexture(d.titleTex)
		return fmt.Errorf("update close button: %w", err)
	}
	d.cachedManifest = vl.Manifest()
	closeBtn.OnClick = func() {
		d.ops.Abort()
		app.CloseModal()
	}
	d.closeBtn = closeBtn

	opCtx, ok := d.ops.Begin(d.ctx)
	if !ok {
		sdl.DestroyTexture(d.titleTex)
		return fmt.Errorf("update already running")
	}
	go func() {
		err := d.run(opCtx)
		d.complete(opCtx, err)
	}()
	app.OpenModal(d)
	return nil
}

// run performs the actual download+copy synchronously; the spawning goroutine
// wraps it with guard bookkeeping. The worker never mutates d.cfg, saves
// config, or calls onDone — on success those actions are posted to the main
// thread (scheduleSuccess), because onDone refreshes SDL-backed widgets.
func (d *mxlUpdateDialog) run(opCtx context.Context) error {
	d.mu.Lock()
	d.active = true
	d.mu.Unlock()

	m := d.manifest()
	var tag string
	if m != nil {
		tag = m.Tag
		d.mu.Lock()
		d.tag = tag // status must cite what was actually installed, even on a fresh fetch
		d.mu.Unlock()
	}
	dir := d.mxlDir
	err := launcher.InstallMXL(opCtx, dir, m, d.cfg.PreferredMirror,
		func(doneFiles, totalFiles int, _, _ int64, curFile string) {
			frac := float32(0)
			if totalFiles > 0 {
				frac = float32(doneFiles) / float32(totalFiles)
			}
			d.mu.Lock()
			d.frac = frac
			d.label = curFile
			d.mu.Unlock()
		})
	if err == nil {
		d.mu.Lock()
		d.frac = 0
		d.label = "Copying Diablo II game data…"
		d.mu.Unlock()
		err = launcher.CopyBaseMPQs(filepath.Dir(dir), dir)
	}
	return d.completeRun(opCtx, tag, err)
}

// completeRun applies run()'s completion policy under real guard semantics:
// it releases the operation, suppresses every side effect when the user
// dismissed the run mid-flight, and otherwise schedules the success actions
// on the main thread. Split from run so the abort-wins-over-completion
// decision is drivable without the download path — opguard's Abort/End
// linearization is what makes the AbortedByUser read below immune to a
// close racing the worker's release.
func (d *mxlUpdateDialog) completeRun(opCtx context.Context, tag string, err error) error {
	d.ops.End()
	if opguard.AbortedByUser(opCtx) {
		return err // completion path suppresses anyway
	}
	if err == nil {
		d.scheduleSuccess(tag)
	}
	return err
}

// scheduleSuccess hands the successful-update side effects to the App's main
// thread. A rejected post means the app is tearing down: running the config
// save or the widget refresh on this goroutine would race SDL teardown, so
// the outcome is dropped with a note instead of executed off-thread.
func (d *mxlUpdateDialog) scheduleSuccess(tag string) {
	if !d.app.PostCompletion(func() { d.applySuccess(tag) }) {
		fmt.Fprintln(os.Stderr, "mxl update: app is stopping; new version not recorded")
	}
}

// applySuccess records the installed tag in config, persists it, and refreshes
// main-view widgets. It must run on the main thread only — it is executed by
// the closure scheduleSuccess posts.
func (d *mxlUpdateDialog) applySuccess(tag string) {
	d.cfg.MXLVersion = tag
	if serr := launcher.SaveConfig(d.cfg); serr != nil {
		fmt.Fprintln(os.Stderr, "config save:", serr)
	}
	if d.onDone != nil {
		d.onDone()
	}
}

// complete records a finished run's outcome under one lock section: the run
// flag resets first, then exactly one of error/success lands — a cancellation
// keeps whatever dialog state existed, so it never becomes success or
// failure (the modal is closing anyway; the context error is expected noise).
func (d *mxlUpdateDialog) complete(opCtx context.Context, runErr error) {
	cancelled := opguard.AbortedByUser(opCtx)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.active = false
	d.frac = 0
	d.label = ""
	switch {
	case cancelled:
		// dismissed mid-run: keep whatever dialog state existed
	case runErr != nil:
		d.errMsg = runErr.Error()
	default:
		d.errMsg = ""
		d.done = true
	}
}

// manifest resolves the channel manifest, preferring what the version label
// already fetched and falling back to a fresh fetch (e.g. clicked immediately
// after a toggle before its resolve landed).
func (d *mxlUpdateDialog) manifest() *launcher.Manifest {
	if d.cachedManifest != nil {
		return d.cachedManifest
	}
	m, _ := launcher.FetchManifest(d.ctx, d.cfg.Channel)
	return m
}

// updateDialogStatus is the snapshot of dialog state that drives the status
// line, filled under one lock acquisition so the decision never mixes two
// moments in time (e.g. active from before a completion and errMsg from
// after it — the torn read the old desiredStatus allowed).
type updateDialogStatus struct {
	active bool
	done   bool
	errMsg string
	label  string
	tag    string
}

// updateStatusText renders one coherent snapshot into the dialog's status
// line. Pure: the same snapshot always yields the same string, so the
// success/error/cancelled/working outcomes are table-testable.
func updateStatusText(s updateDialogStatus) string {
	switch {
	case s.done && s.errMsg == "":
		if s.tag != "" {
			return "Updated to " + s.tag + "."
		}
		return "Updated."
	case !s.active && s.errMsg != "":
		return "Failed: " + s.errMsg
	}
	if s.errMsg == "" && s.label != "" {
		return s.label
	}
	return "Working…"
}

func (d *mxlUpdateDialog) desiredStatus() string {
	d.mu.Lock()
	s := updateDialogStatus{
		active: d.active,
		done:   d.done,
		errMsg: d.errMsg,
		label:  d.label,
		tag:    d.tag,
	}
	d.mu.Unlock()
	return updateStatusText(s)
}

func (d *mxlUpdateDialog) Handle(e sdl.Event) {
	d.closeBtn.Handle(e) // always reachable: close cancels the run
}

func (d *mxlUpdateDialog) PointerAt(x, y float32) bool {
	return d.closeBtn.PointerAt(x, y)
}

func (d *mxlUpdateDialog) Draw(r *sdl.Renderer, scale float32) {
	_ = uui.SetColor(r, sdl.Color{A: 170})
	_ = uui.FillRect(r, &sdl.Rect{X: 0, Y: 0, W: int32(float32(d.W) * scale), H: int32(float32(d.H) * scale)})
	panel := uui.Phys(d.Panel.X, d.Panel.Y, d.Panel.W, d.Panel.H, scale)
	uui.RoundRect(r, panel, 10, sdl.Color{R: 20, G: 20, B: 24, A: 245}, sdl.Color{R: 120, G: 120, B: 120, A: 90})
	if d.titleTex != nil {
		tw, th := uui.TexSize(d.titleTex)
		tx, ty := uui.Pos(d.Panel.X+24, d.Panel.Y+18, scale)
		_ = uui.CopyTex(r, d.titleTex, nil, &sdl.Rect{X: tx, Y: ty, W: tw, H: th})
	}
	d.syncStatus()
	if d.statusTex != nil {
		sw, sh := uui.TexSize(d.statusTex)
		sx, sy := uui.Pos(d.Panel.X+24, d.Panel.Y+56, scale)
		_ = uui.CopyTex(r, d.statusTex, nil, &sdl.Rect{X: sx, Y: sy, W: sw, H: sh})
	}
	d.mu.Lock()
	active, frac, label := d.active, d.frac, d.label
	done := d.done
	d.mu.Unlock()
	if active || (done && false) {
		_ = d.progress.Set(r, frac, label) // tolerate: stale label retries next frame
		d.progress.Draw(r, scale)
	}
	d.closeBtn.Draw(r, scale)
}

// syncStatus mirrors dialog_d2gl.go: rebuild on text change, retain prior tex
// on rasterize failure and retry next frame.
func (d *mxlUpdateDialog) syncStatus() {
	want := d.desiredStatus()
	if want == d.statusText {
		return
	}
	tex, err := uui.TextTexture(d.r, d.bodyF, want, sdl.Color{R: 210, G: 210, B: 210, A: 255})
	if err != nil {
		return
	}
	if d.statusTex != nil {
		sdl.DestroyTexture(d.statusTex)
	}
	d.statusTex = tex
	d.statusText = want
}

// Destroy releases everything the dialog allocated (uui.Destroy contract).
func (d *mxlUpdateDialog) Destroy() {
	if d.titleTex != nil {
		sdl.DestroyTexture(d.titleTex)
		d.titleTex = nil
	}
	if d.statusTex != nil {
		sdl.DestroyTexture(d.statusTex)
		d.statusTex = nil
	}
	uui.Destroy(d.progress)
	uui.Destroy(d.closeBtn)
}

// Compile-time interface checks.
var (
	_ uui.Widget             = (*mxlUpdateDialog)(nil)
	_ interface{ Destroy() } = (*mxlUpdateDialog)(nil)
)
