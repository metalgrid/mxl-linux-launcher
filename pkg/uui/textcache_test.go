package uui

import (
	"os"
	"runtime"
	"testing"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"
)

func newTextTestApp(t *testing.T) (*App, *Font) {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	t.Setenv("SDL_VIDEO_DRIVER", "dummy")
	t.Setenv("SDL_RENDER_DRIVER", "software")
	t.Setenv("UI_SCALE", "")
	a, err := NewApp("text resize test", 900, 600, os.DirFS("../../assets"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		a.Close()
		if len(textRasters) != 0 || len(textApps) != 0 {
			t.Errorf("text cache survives shutdown: %d rasters, %d apps", len(textRasters), len(textApps))
		}
	})
	font, err := a.Font("fonts/RobotoCondensed.ttf", 16)
	if err != nil {
		t.Fatal(err)
	}
	return a, font
}

func TestTextRasterFollowsWindowResize(t *testing.T) {
	a, font := newTextTestApp(t)
	font.Bold(true)
	label, err := NewLabel(a.Renderer, font.Font, "Resize this text", sdl.Color{A: 255}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	wrapped, err := WrapTexture(a.Renderer, font.Font, "Wrapped text should retain its logical width after resizing.", sdl.Color{A: 255}, 140, a.Scale)
	if err != nil {
		t.Fatal(err)
	}
	input, err := NewTextInput(a, a.Renderer, font.Font, "Enter text", 0, 0, 300, 30)
	if err != nil {
		t.Fatal(err)
	}
	input.Text = "Keep my input"
	a.SetFocus(input)
	a.OpenModal(input)
	originalFont := font.Font
	originalLabel := label.Tex

	for _, width := range []int32{1350, 1800, 720, 900, 1503} {
		if !sdl.SetWindowSize(a.Window, width, width*2/3) {
			t.Fatal(sdl.GetError())
		}
		a.updateScale()
		wantScale := float32(width) / 900
		if a.Scale != wantScale || a.mouseScale != 1/wantScale {
			t.Fatalf("width %d: scale=%v mouse=%v", width, a.Scale, a.mouseScale)
		}
		if font.Font != originalFont || label.Tex != originalLabel {
			t.Fatal("resize changed an ownership handle")
		}
		if ttf.GetFontSize(font.Font) != 16*a.Scale || ttf.GetFontStyle(font.Font)&ttf.StyleBold == 0 {
			t.Fatal("resize lost the font size or bold style")
		}
		if a.focus != input || a.modal != input || input.Text != "Keep my input" {
			t.Fatal("resize changed input or modal state")
		}
		for _, handle := range []*sdl.Texture{label.Tex, wrapped} {
			w, h := texSize(handle)
			raster := textRasters[handle]
			current := resolveTextRaster(handle)
			if current == handle || raster.scale != a.Scale {
				t.Fatal("resize did not refresh the text raster")
			}
			fresh, err := rasterText(a.Renderer, font.Font, raster.text, raster.color, raster.wrap, a.Scale, raster.wrapped)
			if err != nil {
				t.Fatal(err)
			}
			fw, fh := texSize(fresh)
			sdl.DestroyTexture(fresh)
			if w != fw || h != fh {
				t.Fatalf("cached raster=%dx%d, fresh=%dx%d", w, h, fw, fh)
			}
			if resolveTextRaster(handle) != current {
				t.Fatal("unchanged scale rebuilt the raster")
			}
		}
		lw, lh := label.Size()
		pw, ph := texSize(label.Tex)
		if lw != int32(float32(pw)/a.Scale) || lh != int32(float32(ph)/a.Scale) {
			t.Fatalf("logical size %dx%d does not match raster %dx%d at scale %v", lw, lh, pw, ph, a.Scale)
		}
		label.Draw(a.Renderer, a.Scale)
	}

	// Direct SDL destruction must remove metadata and the replacement raster.
	sdl.DestroyTexture(wrapped)
	if _, ok := textRasters[wrapped]; ok {
		t.Fatal("destroyed texture remains in the cache")
	}
	label.Destroy()
	if _, ok := textRasters[originalLabel]; ok {
		t.Fatal("destroyed label remains in the cache")
	}
	// Leave a resized label alive to test renderer shutdown ordering.
	last, err := NewLabel(a.Renderer, font.Font, "Shutdown", sdl.Color{A: 255}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.resizeFonts(2); err != nil {
		t.Fatal(err)
	}
	texSize(last.Tex)
}

func TestTextRasterRetainsPreviousTextureOnFailure(t *testing.T) {
	a, font := newTextTestApp(t)
	tex, err := TextTexture(a.Renderer, font.Font, "Retry", sdl.Color{A: 255})
	if err != nil {
		t.Fatal(err)
	}
	raster := textRasters[tex]
	if err := a.resizeFonts(2); err != nil {
		t.Fatal(err)
	}
	raster.font = nil
	if got := resolveTextRaster(tex); got != tex || raster.scale != 1 {
		t.Fatal("failed raster replaced the last valid texture")
	}
	raster.font = font.Font
	previous := resolveTextRaster(tex)
	if previous == tex || raster.scale != 2 {
		t.Fatal("raster did not recover after failure")
	}
	if err := a.resizeFonts(3); err != nil {
		t.Fatal(err)
	}
	raster.font = nil
	if got := resolveTextRaster(tex); got != previous || raster.scale != 2 {
		t.Fatal("failed refresh discarded the previous replacement")
	}
	raster.font = font.Font
	if got := resolveTextRaster(tex); got == previous || raster.scale != 3 {
		t.Fatal("replacement did not recover after failure")
	}
}

func TestDelayedWrappedTextUsesCurrentScale(t *testing.T) {
	a, font := newTextTestApp(t)
	if err := a.resizeFonts(2); err != nil {
		t.Fatal(err)
	}
	tex, err := WrapTexture(a.Renderer, font.Font, "Delayed news with several words", sdl.Color{A: 255}, 100, 1)
	if err != nil {
		t.Fatal(err)
	}
	if raster := textRasters[tex]; raster.scale != 2 {
		t.Fatal("new text used the startup scale")
	}
	fresh, err := rasterText(a.Renderer, font.Font, "Delayed news with several words", sdl.Color{A: 255}, 100, 2, true)
	if err != nil {
		t.Fatal(err)
	}
	defer sdl.DestroyTexture(fresh)
	w, h := texSize(tex)
	fw, fh := texSize(fresh)
	if w != fw || h != fh {
		t.Fatalf("delayed wrap=%dx%d, want %dx%d", w, h, fw, fh)
	}
}
