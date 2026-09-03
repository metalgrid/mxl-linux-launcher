// Command mxl-launcher is the native Linux launcher for Median XL, built on a
// small SDL3/FreeType UI layer (github.com/metalgrid/mxl-linux-launcher/pkg/uui).
package main

import (
	"context"
	"fmt"
	"os"
	"runtime/debug"

	"github.com/jupiterrider/purego-sdl3/sdl"

	"github.com/metalgrid/mxl-linux-launcher/pkg/uui"

	"github.com/metalgrid/mxl-linux-launcher/assets"
	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
	"github.com/metalgrid/mxl-linux-launcher/internal/ui"
)

// version is the -ldflags override (build-appimage.sh stamps git describe
// here). Plain `go build` leaves it "dev"; versionLabel() then falls back to
// the VCS revision Go records in the build info automatically.
var version = "dev"

// versionLabel resolves the string the corner label shows: the -ldflags stamp
// when set, otherwise the short VCS revision from the embedded build info
// (marked ".dirty" for uncommitted trees), else "dev".
func versionLabel() string {
	if version != "dev" {
		return version
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	var rev string
	dirty := false
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if rev == "" {
		return "dev"
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if dirty {
		rev += ".dirty"
	}
	return rev
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// run starts the app and defers App.Close so SDL resources and the extracted
// font temp dir are released on every exit path (including scene-build errors).
// The context spans the whole process: HTTP and blocking process calls derive
// from it, so they are cancelled once the app begins shutting down.
func run() error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Wayland compositors match this ID to mxl-launcher.desktop to resolve the
	// taskbar icon. Set it before SDL creates the window.
	_ = sdl.SetHint(sdl.HintAppID, "mxl-launcher")
	_ = sdl.SetHint(sdl.HintAppName, "Median XL Launcher")

	app, err := uui.NewApp("Median XL Launcher", ui.DesignW(), ui.DesignH(), assets.FS())
	if err != nil {
		return fmt.Errorf("init: %w", err)
	}
	defer app.Close()

	if err := app.LoadWindowIcon("icon.ico"); err != nil {
		fmt.Fprintln(os.Stderr, "window icon:", err)
	}
	if err := app.LoadCursors(
		"cursors/d2r-pointing-hand.png",
		"cursors/d2r-clicking-hand.png",
		4, 11,
	); err != nil {
		fmt.Fprintln(os.Stderr, "cursor:", err)
	}

	// One process-scoped SDL file picker; stopped before App.Close (deferred
	// later => runs first under LIFO) so no native dialog launches during SDL
	// teardown.
	picker := uui.NewSDLFilePicker(app)
	defer picker.Stop()

	cfg, err := launcher.LoadConfig(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		cfg = &launcher.Config{}
	}

	scene, err := ui.BuildScene(ctx, app, cfg, picker, versionLabel())
	if err != nil {
		return fmt.Errorf("scene: %w", err)
	}
	app.Run(scene)
	return nil
}
