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

// d2glDialog is the modal that installs (or shows progress of) the d2gl-mxl HD
// graphics driver. Opened from Settings. Runs InstallD2GL on a goroutine; the
// main thread polls the mutex-guarded state each draw to update the status line
// and progress bar. Close is blocked while the install is in flight.
type d2glDialog struct {
	ctx    context.Context
	app    *uui.App
	r      *sdl.Renderer
	mxlDir string
	W, H   int32
	Panel  sdl.Rect

	titleF, bodyF, smallF *ttf.Font
	titleTex              *sdl.Texture
	progress              *uui.ProgressBar
	closeBtn              *uui.Button

	statusText string
	statusTex  *sdl.Texture
	statusErr  error // last syncStatus rasterize failure; cleared on success

	ops opguard.Guard // registers the install; aborted when the dialog closes

	mu     sync.Mutex
	active bool
	frac   float32
	label  string
	errMsg string
	done   bool
}

// NewD2GLDialog builds the dialog for cfg.MedianXLDir and, once every widget is
// in place, kicks off the install on a goroutine. Any font or widget failure
// is returned before the goroutine starts so a half-built dialog is never shown
// or run.
func NewD2GLDialog(ctx context.Context, app *uui.App, cfg *launcher.Config) (*d2glDialog, error) {
	r := app.Renderer
	roboto := "fonts/RobotoCondensed.ttf"
	titleF, err := app.Font(roboto, 20)
	if err != nil {
		return nil, fmt.Errorf("d2gl title font: %w", err)
	}
	bodyF, err := app.Font(roboto, 16)
	if err != nil {
		return nil, fmt.Errorf("d2gl body font: %w", err)
	}
	smallF, err := app.Font(roboto, 12)
	if err != nil {
		return nil, fmt.Errorf("d2gl small font: %w", err)
	}

	const pw, ph = int32(520), int32(220)
	px := (int32(900) - pw) / 2
	py := (int32(600) - ph) / 2

	d := &d2glDialog{
		ctx: ctx, app: app, r: r, mxlDir: cfg.MedianXLDir,
		W: 900, H: 600,
		Panel:  sdl.Rect{X: px, Y: py, W: pw, H: ph},
		titleF: titleF.Font, bodyF: bodyF.Font, smallF: smallF.Font,
	}
	d.titleTex, err = uui.TextTexture(r, d.titleF, "Unofficial Graphics Driver", theme.Amber)
	if err != nil {
		return nil, fmt.Errorf("d2gl title texture: %w", err)
	}
	d.progress, err = uui.NewProgressBar(r, d.smallF, px+24, py+96, pw-48, 18)
	if err != nil {
		sdl.DestroyTexture(d.titleTex)
		return nil, fmt.Errorf("d2gl progress bar: %w", err)
	}
	closeBtn, err := uui.NewButton(r, d.bodyF, "Close", px+pw-110, py+ph-48, 90, 34)
	if err != nil {
		sdl.DestroyTexture(d.titleTex)
		return nil, fmt.Errorf("d2gl close button: %w", err)
	}
	closeBtn.OnClick = func() {
		// Closing during an active install cancels it: an escape hatch beats
		// trapping the user behind an unbounded download.
		d.ops.Abort()
		app.CloseModal()
	}
	d.closeBtn = closeBtn

	opCtx, ok := d.ops.Begin(d.ctx)
	if !ok {
		sdl.DestroyTexture(d.titleTex)
		return nil, fmt.Errorf("d2gl install already running")
	}
	go func() {
		err := launcher.InstallD2GL(opCtx, d.mxlDir, func(frac float32, label string) {
			d.mu.Lock()
			d.frac = frac
			d.label = label
			d.mu.Unlock()
		})
		d.ops.End()
		if opguard.AbortedByUser(opCtx) {
			return // dialog closed mid-install; nothing left to update
		}
		d.mu.Lock()
		d.active = false
		d.frac = 0
		d.errMsg = ""
		if err != nil {
			d.errMsg = err.Error()
		}
		d.done = true
		d.mu.Unlock()
	}()
	return d, nil
}

func (d *d2glDialog) desiredStatus() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.done {
		if d.errMsg != "" {
			return "Failed: " + d.errMsg
		}
		return "Unofficial graphics driver installed."
	}
	if d.label != "" {
		return d.label
	}
	return "Working…"
}

// Destroy releases everything the dialog allocated when the modal tree tears
// down (uui.Destroy falls through to it); idempotent like the widget methods.
// Runs on the main thread like every other texture operation.
func (d *d2glDialog) Destroy() {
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

// syncStatus rebuilds the status texture when its text changes. The replacement
// is built before the old texture is freed, and on failure statusText is left
// unchanged so the next frame retries rather than leaving the line permanently
// blank; the last error is retained on the dialog for observability.
func (d *d2glDialog) syncStatus() {
	want := d.desiredStatus()
	if want == d.statusText {
		return
	}
	tex, err := uui.TextTexture(d.r, d.bodyF, want, sdl.Color{R: 210, G: 210, B: 210, A: 255})
	if err != nil {
		d.statusErr = err
		return
	}
	d.statusErr = nil
	if d.statusTex != nil {
		sdl.DestroyTexture(d.statusTex)
	}
	d.statusTex = tex
	d.statusText = want
}

func (d *d2glDialog) Handle(e sdl.Event) {
	// Close stays interactive during the install: blocking every exit turned
	// any stall into a trap. Close also aborts the run (see OnClick).
	d.closeBtn.Handle(e)
}

func (d *d2glDialog) PointerAt(x, y float32) bool {
	return d.closeBtn.PointerAt(x, y)
}

func (d *d2glDialog) Draw(r *sdl.Renderer, scale float32) {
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
	active := d.active
	frac := d.frac
	label := d.label
	d.mu.Unlock()
	if active {
		_ = d.progress.Set(r, frac, label) // tolerate: prior label retained on failure; stale label retries next frame
		d.progress.Draw(r, scale)
	}

	d.closeBtn.Draw(r, scale)
}
