package uui

import (
	"unsafe"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"
)

// SDL rendering and these maps belong to the main thread. The original texture
// remains the ownership handle. Helpers resolve it to the current pixel raster.
var textApps = map[*sdl.Renderer]*App{}
var textRasters = map[*sdl.Texture]*textRaster{}

type textRaster struct {
	app         *App
	font        *ttf.Font
	text        string
	color       sdl.Color
	wrap        int32
	wrapped     bool
	scale       float32
	replacement *sdl.Texture
}

const textRasterProperty = "uui.text-raster"

// SDL calls this even when a caller destroys a texture directly. Only native
// pointers cross the callback boundary; the map keeps Go records alive.
var cleanupTextRaster = sdl.NewCleanupPropertyCallback(func(_, value unsafe.Pointer) {
	handle := (*sdl.Texture)(value)
	if raster := textRasters[handle]; raster != nil {
		delete(textRasters, handle)
		if raster.replacement != nil {
			sdl.DestroyTexture(raster.replacement)
		}
	}
})

func cacheTextRaster(tex *sdl.Texture, raster *textRaster) error {
	textRasters[tex] = raster
	if !sdl.SetPointerPropertyWithCleanup(sdl.GetTextureProperties(tex), textRasterProperty,
		unsafe.Pointer(tex), cleanupTextRaster, nil) {
		// SDL also calls the cleanup callback when registration fails.
		delete(textRasters, tex)
		return sdlError("track text texture")
	}
	return nil
}

func resolveTextRaster(handle *sdl.Texture) *sdl.Texture {
	raster := textRasters[handle]
	if raster == nil {
		return handle
	}
	if raster.scale != raster.app.Scale {
		tex, err := rasterText(raster.app.Renderer, raster.font, raster.text,
			raster.color, raster.wrap, raster.app.Scale, raster.wrapped)
		if err == nil {
			if raster.replacement != nil {
				sdl.DestroyTexture(raster.replacement)
			}
			raster.replacement = tex
			raster.scale = raster.app.Scale
		}
	}
	if raster.replacement != nil {
		return raster.replacement
	}
	return handle
}

// Release replacements before SDL destroys renderer-owned textures in an
// unspecified order. Handle cleanup callbacks then only remove map entries.
func (a *App) closeTextRasters() {
	for _, raster := range textRasters {
		if raster.app == a && raster.replacement != nil {
			sdl.DestroyTexture(raster.replacement)
			raster.replacement = nil
		}
	}
	delete(textApps, a.Renderer)
}

// logicalTextSize converts the current raster dimensions to design pixels.
func logicalTextSize(tex *sdl.Texture) (int32, int32) {
	w, h := texSize(tex)
	if raster := textRasters[tex]; raster != nil {
		return int32(float32(w) / raster.scale), int32(float32(h) / raster.scale)
	}
	return w, h
}
