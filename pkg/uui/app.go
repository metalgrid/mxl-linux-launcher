package uui

import (
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/jupiterrider/purego-sdl3/img"
	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"
)

// App owns the SDL window, renderer, display scale, font cache, and the
// top-level event loop. A launcher builds a scene of Widgets and hands them to
// Run. All DPI handling lives here so widgets render at full physical
// resolution and never get compositor-upscaled (the Fyne failure mode).
type App struct {
	Window   *sdl.Window
	Renderer *sdl.Renderer
	Scale    float32        // backbuffer pixels per design pixel
	assetsFS fs.FS          // bundled assets, used for fonts/cursors/images
	fontExtr *fontExtractor // lazily created temp dir for extracted .ttf
	designW  int32
	// mouseScale converts SDL3 window-logical mouse coords to design coords
	// (= pixelDensity / Scale). 1.0 when the window is exactly the design size;
	// >1 on a tiled/resized window whose logical size differs from the design.
	// Applied in Run so widgets hit-test in the same space they draw to.
	mouseScale float32

	fonts map[fontKey]*Font
	modal Widget     // non-nil while a Popup is open; receives all input
	focus *TextInput // non-nil while a TextInput has keyboard focus

	// Overlay stack: transient anchored surfaces (e.g. context menus) drawn
	// above everything. While non-empty, the TOP overlay receives input
	// exclusively — a menu never leaks clicks into layers beneath. Ownership
	// transfers to the App on push: PopOverlay/Close release the trees.
	overlays []Widget

	defaultCursor *sdl.Cursor
	pointerCursor *sdl.Cursor
	pointerActive bool

	// Main-thread completion queue: goroutines (e.g. an SDL file-dialog
	// callback running on an SDL thread) hand work back to the event loop by
	// posting a func here; Run drains it every frame on the main thread, where
	// SDL/texture/widget calls are safe. compStopped is set in Close before any
	// SDL resource is freed, so a late callback can drop its result instead of
	// touching torn-down state.
	compMu      sync.Mutex
	completions []func()
	compStopped bool
}

type fontKey struct {
	path string
	size int
}

// NewApp initializes SDL/SDL_image/SDL_ttf, creates a window of the given
// design size, and resolves the render scale. assetsFS supplies the bundled
// fonts/cursors/images (paths relative to that FS, e.g. "fonts/fa-solid-900.ttf").
// Close() must be called at shutdown.
//
// DPI strategy (SDL3, native — no sdl2-compat shim): create the window at the
// logical design size with SDL_WINDOW_HIGH_PIXEL_DENSITY, so SDL allocates a
// full-resolution backbuffer for whatever monitor the compositor places us on.
// We disable logical presentation so render coordinates are raw pixels, then
// derive scale = renderOutputWidth / designWidth. A windowing WM (Hyprland)
// may tile/resize the window away from the design size; then SDL3 mouse coords
// arrive in the actual logical window space, not the design grid, so Run
// converts them by mouseScale (= pixelDensity / Scale) before hit-testing.
func NewApp(title string, designW, designH int32, assetsFS fs.FS) (*App, error) {
	sdl.SetHint(sdl.HintRenderVSync, "1")

	if !sdl.Init(sdl.InitVideo) {
		return nil, sdlError("sdl init")
	}
	// SDL3_image loads formats on demand (no IMG_Init); importing the img
	// package dlopens libSDL3_image.so.0 lazily on first use.
	if !ttf.Init() {
		sdl.Quit() // SDL was initialized above; tear it down on the TTF failure
		return nil, sdlError("ttf init")
	}

	var window *sdl.Window
	var renderer *sdl.Renderer
	if !sdl.CreateWindowAndRenderer(title, designW, designH,
		sdl.WindowResizable|sdl.WindowHighPixelDensity, &window, &renderer) {
		// Unwind in reverse init order so no subsystem outlives the one below it.
		ttf.Quit()
		sdl.Quit()
		return nil, sdlError("create window/renderer")
	}
	// Render in pixel space: by default SDL3 keeps render coords 1:1 with the
	// (logical) window size, so Phys()-scaled draws would overflow. Disabled
	// logical presentation gives us the raw pixel-resolution backbuffer.
	sdl.SetRenderLogicalPresentation(renderer, 0, 0, sdl.LogicalPresentationDisabled)
	// Blend mode defaults to NONE, which makes translucent Fill rects overwrite
	// (hiding the background) instead of alpha-blending over it.
	sdl.SetRenderDrawBlendMode(renderer, sdl.BlendModeBlend)

	a := &App{
		Window: window, Renderer: renderer, designW: designW, Scale: 1, mouseScale: 1,
		fonts: map[fontKey]*Font{}, assetsFS: assetsFS,
	}
	a.initScale()
	textApps[renderer] = a
	return a, nil
}

// sdlError wraps the current SDL error string (SDL3 returns failures as false/
// nil rather than errors).
func sdlError(what string) error {
	return &initError{what: what, err: sdl.GetError()}
}

type initError struct {
	what string
	err  string
}

func (e *initError) Error() string {
	if e.err == "" {
		return e.what
	}
	return e.what + ": " + e.err
}

// DisplayMetrics returns the physical resolution (pixels) and wine DPI
// (96 × pixel density) of the display the window is on — used to size wine's
// virtual desktop. Falls back to 1920×1080 / 96 if the display can't be read.
func (a *App) DisplayMetrics() (w, h int32, dpi int) {
	w, h, dpi = 1920, 1080, 96
	id := sdl.GetDisplayForWindow(a.Window)
	if mode := sdl.GetDesktopDisplayMode(id); mode != nil {
		// mode.W/H are the logical mode size; PixelDensity converts both to pixels
		// and is the display scale, so it also drives wine's DPI (96 × scale).
		w = int32(float32(mode.W) * mode.PixelDensity)
		h = int32(float32(mode.H) * mode.PixelDensity)
		if mode.PixelDensity >= 1 {
			dpi = int(mode.PixelDensity*96 + 0.5)
		}
	}
	return
}

// LoadWindowIcon installs a window icon from the App's asset FS. Desktop
// environments using Wayland may instead resolve taskbar icons from the app ID
// and its matching desktop entry, but the window icon remains useful on X11 and
// other backends.
func (a *App) LoadWindowIcon(name string) error {
	data, err := fs.ReadFile(a.assetsFS, name)
	if err != nil {
		return fmt.Errorf("load window icon %s: %w", name, err)
	}
	rw := sdl.IOFromMem(data)
	surface := img.LoadIO(rw, true)
	if surface == nil {
		return fmt.Errorf("load window icon %s: %s", name, sdl.GetError())
	}
	defer sdl.DestroySurface(surface)
	if !sdl.SetWindowIcon(a.Window, surface) {
		return fmt.Errorf("set window icon %s: %s", name, sdl.GetError())
	}
	return nil
}

// LoadCursors installs custom default and clickable-control cursors from PNG
// files bundled in the App's asset FS. Both cursors are loaded atomically; on
// failure SDL's system cursor is left active. The hotspot coordinates are in
// image pixels.
func (a *App) LoadCursors(defaultPath, pointerPath string, hotX, hotY int32) error {
	defaultCursor, err := loadColorCursor(a.assetsFS, defaultPath, hotX, hotY)
	if err != nil {
		return err
	}
	pointerCursor, err := loadColorCursor(a.assetsFS, pointerPath, hotX, hotY)
	if err != nil {
		sdl.DestroyCursor(defaultCursor)
		return err
	}

	if !sdl.SetCursor(defaultCursor) {
		sdl.DestroyCursor(defaultCursor)
		sdl.DestroyCursor(pointerCursor)
		return sdlError("set cursor")
	}
	if a.defaultCursor != nil {
		sdl.DestroyCursor(a.defaultCursor)
		sdl.DestroyCursor(a.pointerCursor)
	}
	a.defaultCursor = defaultCursor
	a.pointerCursor = pointerCursor
	a.pointerActive = false
	return nil
}

func loadColorCursor(fsys fs.FS, name string, hotX, hotY int32) (*sdl.Cursor, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, fmt.Errorf("load cursor %s: %w", name, err)
	}
	rw := sdl.IOFromMem(data)
	surface := img.LoadIO(rw, true)
	if surface == nil {
		return nil, fmt.Errorf("load cursor %s: %s", name, sdl.GetError())
	}
	defer sdl.DestroySurface(surface)

	width, height, hotX, hotY := halfCursorGeometry(surface.W, surface.H, hotX, hotY)
	scaled := sdl.ScaleSurface(surface, width, height, sdl.ScaleModeLinear)
	if scaled == nil {
		return nil, fmt.Errorf("scale cursor %s: %s", name, sdl.GetError())
	}
	defer sdl.DestroySurface(scaled)

	cursor := sdl.CreateColorCursor(scaled, hotX, hotY)
	if cursor == nil {
		return nil, fmt.Errorf("create cursor %s: %s", name, sdl.GetError())
	}
	return cursor, nil
}

func halfCursorGeometry(width, height, hotX, hotY int32) (int32, int32, int32, int32) {
	return max(width/2, 1), max(height/2, 1), hotX / 2, hotY / 2
}

// Close releases all SDL resources and removes any extracted font temp
// files. Cached TTF fonts are closed before the temp dir is removed so no
// open handle keeps those files in use. Safe to defer at the end of main.
func (a *App) Close() {
	// Stop the main-thread queue first: a dialog callback that is still in
	// flight must not post widget work that would run after the resources below
	// are freed.
	a.stopCompletions()
	a.disposeTransient() // modal + overlay textures before renderer teardown
	a.closeTextRasters()
	for _, f := range a.fonts {
		ttf.CloseFont(f.Font)
	}
	if a.fontExtr != nil {
		a.fontExtr.close() // removes the extracted-font temp dir
	}
	if a.defaultCursor != nil {
		sdl.SetCursor(nil)
		sdl.DestroyCursor(a.defaultCursor)
		sdl.DestroyCursor(a.pointerCursor)
	}
	if a.Renderer != nil {
		sdl.DestroyRenderer(a.Renderer)
	}
	if a.Window != nil {
		sdl.DestroyWindow(a.Window)
	}
	ttf.Quit()
	sdl.Quit() // SDL3_image needs no shutdown call
}

// PostCompletion schedules f to run on the main thread inside the event loop.
// Safe from any goroutine. It returns false once the App is stopping, so a
// caller (e.g. an SDL dialog callback) can drop its result without risking
// widget/texture work after SDL teardown has begun.
func (a *App) PostCompletion(f func()) bool {
	a.compMu.Lock()
	defer a.compMu.Unlock()
	if a.compStopped {
		return false
	}
	a.completions = append(a.completions, f)
	return true
}

// drainCompletions runs every queued completion on the main thread and clears
// the queue. Called once per frame from Run.
func (a *App) drainCompletions() {
	a.compMu.Lock()
	if a.compStopped {
		a.compMu.Unlock()
		return
	}
	pending := a.completions
	a.completions = nil
	a.compMu.Unlock()
	for _, f := range pending {
		f()
	}
}

// stopCompletions marks the queue stopped and drops pending callbacks so
// nothing runs after Close begins freeing SDL resources.
func (a *App) stopCompletions() {
	a.compMu.Lock()
	a.compStopped = true
	a.completions = nil
	a.compMu.Unlock()
}

// OpenModal shows w as a modal overlay: it receives all input and is drawn on
// top of the scene until CloseModal.
func (a *App) OpenModal(w Widget) { a.modal = w }

// PushOverlay adds w as the top of the overlay stack. It is drawn above all
// other layers and, until popped, receives input exclusively. Texture-tree
// ownership transfers to the App.
func (a *App) PushOverlay(w Widget) { a.overlays = append(a.overlays, w) }

// PopOverlay removes and destroys the top overlay. No-op on an empty stack.
func (a *App) PopOverlay() {
	if n := len(a.overlays); n > 0 {
		Destroy(a.overlays[n-1])
		a.overlays[n-1] = nil
		a.overlays = a.overlays[:n-1]
	}
}

// disposeTransient releases the modal and every overlay's widget tree.
func (a *App) disposeTransient() {
	if a.modal != nil {
		Destroy(a.modal)
		a.modal = nil
	}
	for i := len(a.overlays) - 1; i >= 0; i-- {
		Destroy(a.overlays[i])
		a.overlays[i] = nil
	}
	a.overlays = nil
}

// CloseModal dismisses the current modal and releases every GPU texture its
// widget tree owns — modals are rebuilt on each open, so without this they
// leak renderer memory per open. The scene's long-lived widgets stay
// untouched; App.Close tears those down with the renderer.
func (a *App) CloseModal() {
	a.disposeTransient()
}

// SetFocus gives keyboard focus to a TextInput (clearing any previous one) and
// starts SDL text input so IME/compose events feed the focused field.
func (a *App) SetFocus(t *TextInput) {
	if a.focus != nil && a.focus != t {
		a.focus.setFocused(false)
	}
	a.focus = t
	if t != nil {
		t.setFocused(true)
	}
}

// ClearFocus drops keyboard focus and stops SDL text input.
func (a *App) ClearFocus() {
	if a.focus != nil {
		a.focus.setFocused(false)
	}
	a.focus = nil
}

// Font returns a cached font for the given virtual asset path and logical
// size, opening it at physical resolution on first use. The .ttf is extracted
// from the App's asset FS into a private temp dir (SDL_ttf needs a real path)
// on first request and reused for every size.
func (a *App) Font(path string, size int) (*Font, error) {
	k := fontKey{path: path, size: size}
	if f, ok := a.fonts[k]; ok {
		return f, nil
	}
	if a.fontExtr == nil {
		ex, err := newFontExtractor(a.assetsFS)
		if err != nil {
			return nil, fmt.Errorf("prepare fonts: %w", err)
		}
		a.fontExtr = ex
	}
	real, err := a.fontExtr.path(path)
	if err != nil {
		return nil, fmt.Errorf("extract font %s: %w", path, err)
	}
	f, err := LoadFont(real, size, a.Scale)
	if err != nil {
		return nil, err
	}
	a.fonts[k] = f
	return f, nil
}

// fontExtractor writes bundled .ttf assets into a temp dir on demand and maps
// their virtual (asset-FS-relative) paths to the extracted file paths, so
// SDL_ttf — which takes a filesystem path — can open fonts that live in an
// embed.FS. The temp dir is removed on close.
type fontExtractor struct {
	fsys  fs.FS
	dir   string
	paths map[string]string // virtual -> extracted path
}

func newFontExtractor(fsys fs.FS) (*fontExtractor, error) {
	dir, err := os.MkdirTemp("", "uui-fonts-*")
	if err != nil {
		return nil, err
	}
	return &fontExtractor{fsys: fsys, dir: dir, paths: map[string]string{}}, nil
}

// path returns the extracted file path for the virtual asset name, extracting
// it on first use and caching the result. Concurrent first-use of the same name
// is serialized by the SDL event loop (Font is only called on the main thread).
func (e *fontExtractor) path(name string) (string, error) {
	if p, ok := e.paths[name]; ok {
		return p, nil
	}
	data, err := fs.ReadFile(e.fsys, name)
	if err != nil {
		return "", err
	}
	p := filepath.Join(e.dir, filepath.Base(name))
	if err := os.WriteFile(p, data, 0o600); err != nil {
		return "", err
	}
	e.paths[name] = p
	return p, nil
}

func (e *fontExtractor) close() {
	if e != nil && e.dir != "" {
		_ = os.RemoveAll(e.dir)
	}
}

// initScale resolves the initial Scale/mouseScale. SDL3 guarantees a
// SDL_EVENT_WINDOW_PIXEL_SIZE_CHANGED event on creation, which lands once the
// compositor has placed the window on its final monitor — so we pump events
// until it arrives (or a short deadline) before reading the real output size.
// This fixes the Hyprland race where the window is created on one monitor and
// immediately moved to another with a different scale.
func (a *App) initScale() {
	deadline := sdl.GetTicks() + 500 // ms
	settled := false
	for !settled && sdl.GetTicks() < deadline {
		var ev sdl.Event
		for sdl.PollEvent(&ev) {
			if ev.Type() == sdl.EventWindowPixelSizeChanged {
				settled = true
			}
		}
		if !settled {
			sdl.DelayNS(5_000_000) // 5ms
		}
	}
	a.updateScale()
}

// resolveScale returns the effective display scale. If envOverride is set and
// parseable it is used verbatim; otherwise pixelDensity is used (falling back
// to 1.0 when it is non-positive).
func resolveScale(pixelDensity float32, envOverride string) float32 {
	if envOverride != "" {
		if v, err := strconv.ParseFloat(envOverride, 32); err == nil && v > 0 && !math.IsInf(v, 0) {
			return float32(v)
		}
	}
	if pixelDensity <= 0 || math.IsNaN(float64(pixelDensity)) || math.IsInf(float64(pixelDensity), 0) {
		pixelDensity = 1
	}
	return pixelDensity
}
