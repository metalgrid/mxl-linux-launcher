package uui

import (
	"fmt"
	"os"
	"unsafe"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"
)

// Run drives the event loop until the window is closed, dispatching input to
// the scene and redrawing every frame (vsync-capped). Mouse coords arrive in
// window-logical space; scaleMouse maps them onto the design grid so widgets
// hit-test against the same rects they draw.
func (a *App) Run(scene []Widget) {
	for {
		var ev sdl.Event
		for sdl.PollEvent(&ev) {
			switch ev.Type() {
			case sdl.EventQuit, sdl.EventWindowCloseRequested:
				return
			case sdl.EventWindowPixelSizeChanged:
				a.updateScale() // tiled/resized/moved — keep draw+input aligned
			case sdl.EventMouseButtonUp:
				a.scaleMouse(&ev)
				a.ClearFocus() // blur; the clicked TextInput re-claims in its Handle
				a.deliver(ev, scene)
			case sdl.EventMouseMotion:
				a.scaleMouse(&ev)
				a.deliver(ev, scene)
				m := ev.Motion()
				a.updateCursor(m.X, m.Y, scene)
			case sdl.EventMouseButtonDown:
				a.scaleMouse(&ev)
				a.deliver(ev, scene)
			case sdl.EventMouseWheel:
				a.deliver(ev, scene)
			case sdl.EventTextInput:
				if a.focus != nil {
					a.focus.Handle(ev)
				}
			case sdl.EventKeyDown:
				if a.focus != nil {
					a.focus.Handle(ev)
				}
			}
		}
		a.drainCompletions() // run main-thread completions (e.g. dialog results) before redraw
		sdl.SetRenderDrawColor(a.Renderer, 0, 0, 0, 255)
		sdl.RenderClear(a.Renderer)
		for _, w := range scene {
			w.Draw(a.Renderer, a.Scale)
		}
		if a.modal != nil {
			a.modal.Draw(a.Renderer, a.Scale)
		}
		for _, ov := range a.overlays {
			ov.Draw(a.Renderer, a.Scale)
		}
		sdl.RenderPresent(a.Renderer)
		sdl.DelayNS(16_000_000) // ~60fps cap; vsync handles the rest
	}
}

// deliver routes an event to the topmost layer that owns it: overlays first
// (top of stack exclusively), then the modal, then every scene widget.
func (a *App) deliver(ev sdl.Event, scene []Widget) {
	if n := len(a.overlays); n > 0 {
		a.overlays[n-1].Handle(ev)
		return
	}
	if a.modal != nil {
		a.modal.Handle(ev)
		return
	}
	for _, w := range scene {
		w.Handle(ev)
	}
}

func (a *App) updateCursor(x, y float32, scene []Widget) {
	if a.defaultCursor == nil {
		return
	}
	pointer := false
	switch {
	case len(a.overlays) > 0:
		pointer = PointerAt(a.overlays[len(a.overlays)-1], x, y)
	case a.modal != nil:
		pointer = PointerAt(a.modal, x, y)
	default:
		pointer = PointerAtAny(scene, x, y)
	}
	if pointer == a.pointerActive {
		return
	}
	a.pointerActive = pointer
	if pointer {
		sdl.SetCursor(a.pointerCursor)
	} else {
		sdl.SetCursor(a.defaultCursor)
	}
}

// scaleMouse converts a mouse event's X/Y from window-logical space to design
// space, in place. SDL3 reports mouse coords in logical (window) coordinates,
// but a tiling WM may size the window to something other than the design grid,
// so raw coords would miss the drawn widgets. mouseScale = pixelDensity/Scale
// is the exact logical->design factor (1.0 when the window matches the design).
// We mutate the [128]byte event through the same struct overlay the binding's
// accessors use, so every widget's e.Motion()/e.Button() reads corrected coords.
func (a *App) scaleMouse(ev *sdl.Event) {
	if a.mouseScale == 1 {
		return
	}
	switch ev.Type() {
	case sdl.EventMouseMotion:
		m := (*sdl.MouseMotionEvent)(unsafe.Pointer(ev))
		m.X *= a.mouseScale
		m.Y *= a.mouseScale
	case sdl.EventMouseButtonDown, sdl.EventMouseButtonUp:
		m := (*sdl.MouseButtonEvent)(unsafe.Pointer(ev))
		m.X *= a.mouseScale
		m.Y *= a.mouseScale
	}
}

// updateScale recomputes Scale (renderOutputWidth / designWidth) and mouseScale
// (pixelDensity / Scale). Called at startup and whenever the window's pixel
// size changes (resize, monitor move). UI_SCALE overrides Scale for edge cases.
// Fonts retain their pointers. Textures refresh on their next measurement or draw.
func (a *App) updateScale() {
	var pw int32
	if !sdl.GetRenderOutputSize(a.Renderer, &pw, nil) || pw <= 0 || a.designW <= 0 {
		return
	}
	density := float32(pw) / float32(a.designW)
	if err := a.resizeFonts(resolveScale(density, os.Getenv("UI_SCALE"))); err != nil {
		fmt.Fprintln(os.Stderr, "resize fonts:", err)
	}
	a.mouseScale = sdl.GetWindowPixelDensity(a.Window) / a.Scale
}

func (a *App) resizeFonts(scale float32) error {
	if scale == a.Scale {
		return nil
	}
	for key, font := range a.fonts {
		if !ttf.SetFontSize(font.Font, float32(key.size)*scale) {
			err := sdlError("resize font")
			// Keep the previous scale and font sizes if any resize fails.
			for key, font := range a.fonts {
				ttf.SetFontSize(font.Font, float32(key.size)*a.Scale)
			}
			return err
		}
	}
	a.Scale = scale
	return nil
}
