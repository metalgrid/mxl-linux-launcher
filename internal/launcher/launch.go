package launcher

import (
	"context"
	"fmt"
	"os"
)

// DisplaySource supplies the physical display metrics LaunchGame needs to
// size wine's virtual desktop. It is deliberately consumer-owned: the
// launcher does not depend on any UI toolkit — the app (or anything else
// that can report a display) satisfies it as-is.
type DisplaySource interface {
	DisplayMetrics() (w, h int32, dpi int)
}

// OpenURL opens a URL in the user's preferred browser via xdg-open. The process
// is started detached: it only bails if ctx is already cancelled, and is never
// killed once running.
func OpenURL(ctx context.Context, url string) {
	if err := (osRunner{}).Start(ctx, CommandSpec{Name: "xdg-open", Args: []string{url}}); err != nil {
		fmt.Fprintln(os.Stderr, "open url:", err)
	}
}

// LaunchGame starts Median XL under wine, driven by the persisted config.
// Median XL must be launched with the median-xl install folder as the working
// directory, running its own Game.exe with -3dfx (glide driver). The exe path
// is resolved through the prefix's own winepath so it works whether the install
// lives under the prefix's drive_c (C:\...) or anywhere else on disk (Z:\...).
//
// Virtual-desktop setup is a cancellable blocking call; the wine launch itself
// is detached so closing the launcher never kills the running game.
func LaunchGame(ctx context.Context, display DisplaySource, cfg *Config) {
	if cfg.MedianXLDir == "" {
		fmt.Fprintln(os.Stderr, "[launch] median-xl install not configured")
		return
	}
	exe, err := cfg.gameExe(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "[launch] resolve exe:", err)
		return
	}

	if cfg.VirtualDesktop {
		w, h, dpi := display.DisplayMetrics()
		if err := SetVirtualDesktop(ctx, cfg.WinePrefix, true, w, h, dpi); err != nil {
			fmt.Fprintln(os.Stderr, "[launch] virtual desktop:", err)
		} else {
			fmt.Fprintf(os.Stderr, "[launch] virtual desktop %dx%d @ %d dpi\n", w, h, dpi)
		}
	}

	spec := buildLaunchSpec(cfg, exe)
	if err := (osRunner{}).Start(ctx, spec); err != nil {
		fmt.Fprintln(os.Stderr, "[launch]", err)
		return
	}
	fmt.Fprintf(os.Stderr, "[launch] wine %v (cwd=%s prefix=%s wayland=%v)\n", spec.Args, spec.Dir, cfg.WinePrefix, cfg.NativeWayland)
}

// buildLaunchSpec assembles the wine command that runs the game: the exe
// first, then the driver/fullscreen args; the prefix (and, for native
// Wayland, DISPLAY blanking) in the environment; the median-xl folder as the
// working directory; game output wired to the launcher's stdout/stderr.
func buildLaunchSpec(cfg *Config, exe string) CommandSpec {
	args := append([]string{exe}, cfg.launchArgs()...)
	env := []string{"WINEPREFIX=" + cfg.WinePrefix}
	if cfg.NativeWayland {
		// Blank DISPLAY so wine uses its Wayland driver instead of XWayland.
		// (Go's exec lets a later entry override the earlier DISPLAY from os.Environ.)
		env = append(env, "DISPLAY=")
	}
	return CommandSpec{
		Name:   "wine",
		Args:   args,
		Dir:    cfg.gameDir(),
		Env:    env,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
	}
}
