// Command mxl-launcher runs the Median XL launcher with Weld.
package main

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"runtime"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/metalgrid/mxl-linux-launcher/assets"
	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
	"github.com/metalgrid/mxl-linux-launcher/internal/weldui"
	"github.com/metalgrid/weld"
	"github.com/metalgrid/weld/ui"
	"golang.org/x/image/draw"
)

func init() { runtime.LockOSThread() }

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	options := weld.Options{Title: "Median XL Launcher", AppID: "mxl-launcher", Width: 900, Height: 600, MinWidth: 900, MinHeight: 600, Fonts: make(map[string]ui.Font), Cursors: make(map[ui.Cursor]weld.CursorImage)}
	for name, file := range map[string]string{"body": "RobotoCondensed.ttf", "solid": "fa-solid-900.ttf", "brands": "fa-brands-400.ttf", "display": "metamorphous.otf"} {
		font, err := ui.LoadFontFS(assets.FS(), "fonts/"+file)
		if err != nil {
			return err
		}
		options.Fonts[name] = font
	}
	icon, err := ui.LoadImageFS(assets.FS(), "icon.png")
	if err != nil {
		return err
	}
	options.Icon = icon
	for role, file := range map[ui.Cursor]string{ui.CursorDefault: "d2r-pointing-hand.png", ui.CursorPointer: "d2r-clicking-hand.png"} {
		cursor, err := loadCursor("cursors/" + file)
		if err != nil {
			return fmt.Errorf("cursor %s: %w", file, err)
		}
		options.Cursors[role] = cursor
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	return weldui.Run(ctx, options, displaySnapshot)
}

// Weld does not expose monitor metrics. Snapshot SDL's current display on
// the UI thread, not from the Wine worker.
type display struct {
	width, height int32
	dpi           int
}

func (d display) DisplayMetrics() (int32, int32, int) { return d.width, d.height, d.dpi }

func displaySnapshot() launcher.DisplaySource {
	d := display{1920, 1080, 96}
	window := sdl.GetKeyboardFocus()
	if window == nil {
		window = sdl.GetMouseFocus()
	}
	if window != nil {
		if mode := sdl.GetDesktopDisplayMode(sdl.GetDisplayForWindow(window)); mode != nil {
			d.width = int32(float32(mode.W) * mode.PixelDensity)
			d.height = int32(float32(mode.H) * mode.PixelDensity)
			d.dpi = max(96, int(96*mode.PixelDensity+0.5))
		}
	}
	return d
}

func loadCursor(path string) (weld.CursorImage, error) {
	f, err := assets.Open(path)
	if err != nil {
		return weld.CursorImage{}, err
	}
	defer f.Close()
	src, err := png.Decode(f)
	if err != nil {
		return weld.CursorImage{}, err
	}
	size := src.Bounds().Size()
	base := image.NewRGBA(image.Rectangle{Max: size.Div(2)})
	draw.BiLinear.Scale(base, base.Bounds(), src, src.Bounds(), draw.Src, nil)
	small, err := ui.NewImage(base)
	if err != nil {
		return weld.CursorImage{}, err
	}
	large, err := ui.LoadImageFS(assets.FS(), path)
	if err != nil {
		return weld.CursorImage{}, err
	}
	return weld.CursorImage{Image: small, Image2x: large, Hotspot: image.Pt(4, 11).Div(2)}, nil
}
