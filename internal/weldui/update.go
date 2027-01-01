package weldui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
	"github.com/metalgrid/weld/ui/widget"
)

func (s *session) update() {
	cfg := *s.cfg
	if cfg.DiabloIIDir == "" && cfg.MedianXLDir != "" {
		cfg.DiabloIIDir = filepath.Dir(cfg.MedianXLDir)
	}
	s.showMXL(cfg, s.manifest, true)
}

func setupMXLConfig(draft, current launcher.Config) launcher.Config {
	// Keep the configured location when the base install hasn't changed.
	// A different base install gets its own conventional mod directory.
	draft.MedianXLDir = ""
	if draft.DiabloIIDir != "" {
		draft.MedianXLDir = filepath.Join(draft.DiabloIIDir, "median-xl")
		if filepath.Clean(draft.DiabloIIDir) == filepath.Clean(current.DiabloIIDir) && launcher.IsValidMedianXL(current.MedianXLDir) {
			draft.MedianXLDir = current.MedianXLDir
		}
	}
	draft.MXLVersion = ""
	if filepath.Clean(draft.MedianXLDir) == filepath.Clean(current.MedianXLDir) && launcher.IsValidMedianXL(draft.MedianXLDir) {
		draft.MXLVersion = current.MXLVersion
	}
	return draft
}

func (s *session) showMXL(cfg launcher.Config, manifest *launcher.Manifest, updating bool) {
	installed := launcher.IsValidMedianXL(cfg.MedianXLDir)
	action := "Install"
	if installed || updating {
		action = "Update"
	}
	d := s.dialog(action + " Median XL")
	if err := (mxlRequest{cfg: cfg, requireExisting: updating}).validate(); err != nil {
		d.status(err.Error())
		d.button("Setup", 348, 410, 116, s.setup)
		d.button("Close", 480, 410, 116, s.back)
		s.show(d)
		return
	}

	if manifest != nil {
		// InstallMXL validates (and normalizes) the manifest in place.
		copy := *manifest
		copy.Files = slices.Clone(manifest.Files)
		manifest = &copy
	}
	request := mxlRequest{cfg: cfg, manifest: manifest, requireExisting: updating}
	channel := "Stable"
	if cfg.Channel == launcher.ChannelBeta {
		channel = "Beta"
	}
	mirror := cfg.PreferredMirror
	if mirror == "" || mirror == "auto" {
		mirror = "Auto"
	}
	details := fmt.Sprintf("%s channel · Mirror: %s\nDiablo II: %s\nMedian XL: %s", channel, mirror, cfg.DiabloIIDir, cfg.MedianXLDir)
	if manifest != nil {
		details = "Available version: " + manifest.Tag + "\n" + details
	}
	summary := widget.NewParagraph("mxl-summary", details, bodyStyle(15))
	summary.SetMaxLines(7)
	d.add(summary, 22, 66, 576, 140)

	prompt := "This downloads and writes game files to the Median XL folder. Cancelling does not undo files already written."
	if installed && !updating {
		prompt += " Choose Keep existing to save your setup without downloading or changing game files."
	}
	note := widget.NewParagraph("mxl-confirmation", prompt, bodyStyle(15))
	d.add(note, 22, 214, 576, 76)
	progress := widget.NewProgressState()
	style := controlStyle()
	style.Padding = 2
	d.add(widget.NewProgressBarWithState("mxl-progress", progress, style), 22, 320, 576, 16)

	page := &mxlPage{dialog: d, session: s, request: request, progress: progress, action: action}
	page.closeButton = d.button("Cancel", 22, 410, 132, page.dismiss)
	if installed && !updating {
		page.keepButton = d.button("Keep existing", 274, 410, 148, page.keep)
	}
	page.writeButton = d.button(action, 438, 410, 158, page.write)
	d.dismiss = page.dismiss
	s.show(d)
}

type mxlPage struct {
	*dialog
	session                              *session
	request                              mxlRequest
	progress                             *widget.ProgressState
	action                               string
	closeButton, keepButton, writeButton *widget.Button
	stop                                 context.CancelFunc
	pending                              *launcher.Config
	saved, attempted                     bool
}

func (p *mxlPage) dismiss() {
	if p.busy {
		p.stop()
		p.closeButton.SetText("Cancelling…")
		p.status("Cancelling… Waiting for file operations to stop.")
		return
	}
	p.session.back()
}

func (p *mxlPage) keep() {
	if p.busy || p.saved || p.attempted || p.pending != nil {
		return
	}
	request := p.request
	request.requireExisting = true
	if err := request.validate(); err != nil {
		p.status(err.Error())
		return
	}
	p.pending = &request.cfg
	p.save("Setup saved. Kept the existing Median XL installation.")
}

func (p *mxlPage) write() {
	if p.busy {
		return
	}
	if p.saved {
		p.session.back()
		return
	}
	if p.pending != nil {
		p.save("Settings saved.")
		return
	}
	ctx, cancel := context.WithCancel(p.ctx)
	p.stop = cancel
	p.busy = true
	p.attempted = true
	if p.keepButton != nil {
		// Once an update starts, the old files may have been replaced.
		p.keepButton.SetText("Update started")
	}
	p.closeButton.SetText("Cancel")
	p.progress.SetValue(0)
	p.writeButton.SetText("Working…")
	p.status("Preparing…")
	request := p.request
	go func() {
		cfg, err := request.run(ctx, launcher.InstallMXL, func(fraction float32, text string) {
			p.post(func() {
				if ctx.Err() == nil {
					p.progress.SetValue(fraction)
					p.status(text)
				}
			})
		})
		p.post(func() { p.finish(ctx, cfg, err) })
	}()
}

func (p *mxlPage) finish(ctx context.Context, cfg launcher.Config, err error) {
	// Check on the UI thread so a cancel handled before this callback
	// wins even when the file operations had already returned.
	defer p.stop()
	p.stop = nil
	p.busy = false
	p.closeButton.SetText("Close")
	p.writeButton.SetText(p.action)
	switch {
	case ctx.Err() != nil:
		p.status("Cancelled. Files already written were not undone. Settings were not saved.")
	case err != nil:
		p.status("Median XL: " + err.Error())
	default:
		p.progress.SetValue(1)
		p.pending = &cfg
		p.save("Median XL " + cfg.MXLVersion + " is ready.")
	}
}

func (p *mxlPage) save(success string) {
	if err := p.session.save(*p.pending); err != nil {
		p.closeButton.SetText("Close")
		p.writeButton.SetText("Retry save")
		p.status("Cannot save settings: " + err.Error())
		return
	}
	p.pending = nil
	p.saved = true
	p.closeButton.SetText("Close")
	if p.keepButton != nil {
		p.keepButton.SetText("Setup saved")
	}
	p.writeButton.SetText("Done")
	p.status(success)
}

type mxlRequest struct {
	cfg             launcher.Config
	manifest        *launcher.Manifest
	requireExisting bool
}

func (r mxlRequest) validate() error {
	cfg := r.cfg
	if !launcher.IsValidDiabloII(cfg.DiabloIIDir) {
		return fmt.Errorf("select a valid Diablo II: Lord of Destruction folder in Setup")
	}
	if cfg.MedianXLDir == "" {
		return fmt.Errorf("no Median XL destination is configured")
	}
	base, err := os.Stat(cfg.DiabloIIDir)
	if err != nil {
		return fmt.Errorf("check Diablo II folder: %w", err)
	}
	if target, err := os.Stat(cfg.MedianXLDir); err == nil {
		if !target.IsDir() || os.SameFile(base, target) {
			return fmt.Errorf("the Median XL destination must be a separate folder from Diablo II")
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("check Median XL destination: %w", err)
	}
	if r.requireExisting && !launcher.IsValidMedianXL(cfg.MedianXLDir) {
		return fmt.Errorf("no existing Median XL installation at %s", cfg.MedianXLDir)
	}
	return nil
}

type mxlInstaller func(context.Context, string, *launcher.Manifest, string, func(int, int, int64, int64, string)) error

func (r mxlRequest) run(ctx context.Context, install mxlInstaller, progress func(float32, string)) (launcher.Config, error) {
	if err := ctx.Err(); err != nil {
		return launcher.Config{}, err
	}
	if err := r.validate(); err != nil {
		return launcher.Config{}, err
	}
	m := r.manifest
	if m == nil {
		progress(0, "Checking for releases…")
		var err error
		m, err = launcher.FetchManifest(ctx, r.cfg.Channel)
		if err != nil {
			return launcher.Config{}, fmt.Errorf("check for releases: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return launcher.Config{}, err
	}
	progress(0, "Installing Median XL "+m.Tag+"…")
	if err := install(ctx, r.cfg.MedianXLDir, m, r.cfg.PreferredMirror,
		func(done, total int, _, _ int64, file string) {
			progress(float32(done)/float32(total), fmt.Sprintf("%d / %d files verified · %s", done, total, file))
		}); err != nil {
		return launcher.Config{}, fmt.Errorf("install mod files: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return launcher.Config{}, err
	}
	if !launcher.IsValidMedianXL(r.cfg.MedianXLDir) {
		return launcher.Config{}, fmt.Errorf("installation did not produce Game.exe")
	}
	progress(1, "Copying Diablo II game data…")
	// CopyBaseMPQs finishes its atomic copies even if cancellation arrives.
	// Only report success if the operation is still live after it returns.
	if err := launcher.CopyBaseMPQs(r.cfg.DiabloIIDir, r.cfg.MedianXLDir); err != nil {
		return launcher.Config{}, fmt.Errorf("copy Diablo II game data: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return launcher.Config{}, err
	}
	updated := r.cfg
	updated.MXLVersion = m.Tag
	return updated, nil
}
