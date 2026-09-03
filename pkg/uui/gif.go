package uui

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	"image/png"
	"io/fs"

	"github.com/jupiterrider/purego-sdl3/img"
	"github.com/jupiterrider/purego-sdl3/sdl"
)

// AnimatedGIF plays a GIF, advancing frames on a timer. Frames are decoded once
// (with correct disposal handling — the bug we fixed in the Fyne prototype) and
// cached as textures. go-sdl2 v0.4 doesn't wrap IMG_LoadAnimation, so we decode
// with the stdlib and blit frames ourselves.
type AnimatedGIF struct {
	Frames     []*sdl.Texture
	Delays     []uint32 // ms per frame
	X, Y, W, H int32    // logical box (stretched to physical)

	index    int
	nextTime uint32
}

func LoadAnimatedGIF(r *sdl.Renderer, fsys fs.FS, name string, x, y, w, h int32) (*AnimatedGIF, error) {
	frames, delays, err := gifFrames(fsys, name)
	if err != nil {
		return nil, err
	}
	// Reject a GIF that decoded to no frames (or whose frame/delay counts
	// disagree) before Draw indexes an empty or mismatched slice.
	if err := validateGIF(frames, delays); err != nil {
		return nil, err
	}
	g := &AnimatedGIF{X: x, Y: y, W: w, H: h, Delays: normalizeDelays(delays)}
	for _, f := range frames {
		var buf bytes.Buffer
		if err := png.Encode(&buf, f); err != nil {
			g.destroy()
			return nil, err
		}
		rw := sdl.IOFromMem(buf.Bytes())
		surf := img.LoadIO(rw, true)
		if surf == nil {
			g.destroy()
			return nil, fmt.Errorf("load gif frame: %s", sdl.GetError())
		}
		tex := sdl.CreateTextureFromSurface(r, surf)
		sdl.DestroySurface(surf)
		if tex == nil {
			g.destroy()
			return nil, fmt.Errorf("create texture: %s", sdl.GetError())
		}
		g.Frames = append(g.Frames, tex)
	}
	return g, nil
}

// destroy releases textures created during a partial LoadAnimatedGIF so a
// mid-load failure (PNG encode, image load, or texture creation) leaks no GPU
// memory. The full-success path is untouched; scene/App teardown owns those.
func (g *AnimatedGIF) destroy() {
	for _, t := range g.Frames {
		if t != nil {
			destroyTexture(t)
		}
	}
	g.Frames = nil
}

// validateGIF rejects a GIF that decoded to no frames or whose frame and delay
// counts disagree. Draw indexes Delays[0] on the first frame and Delays[index]
// (index wrapped via len(Frames)) thereafter, so either condition would panic.
func validateGIF(frames []image.Image, delays []uint32) error {
	if len(frames) == 0 || len(delays) == 0 {
		return fmt.Errorf("gif has no frames")
	}
	if len(frames) != len(delays) {
		return fmt.Errorf("gif frame/delay mismatch: %d frames, %d delays", len(frames), len(delays))
	}
	return nil
}

// normalizeDelays floors each delay to 80ms. GIF encoders write 0 to mean "as
// fast as possible", which without a floor would advance every tick.
func normalizeDelays(delays []uint32) []uint32 {
	out := make([]uint32, len(delays))
	for i, d := range delays {
		if d < 40 {
			d = 80
		}
		out[i] = d
	}
	return out
}

// Destroy frees every decoded frame texture; also used for mid-load rollback.
func (g *AnimatedGIF) Destroy() { g.destroy() }

func (g *AnimatedGIF) SetRect(r sdl.Rect)   { g.X, g.Y, g.W, g.H = r.X, r.Y, r.W, r.H }
func (g *AnimatedGIF) Size() (int32, int32) { return g.W, g.H }

func (g *AnimatedGIF) Handle(sdl.Event) {}

func (g *AnimatedGIF) Draw(r *sdl.Renderer, scale float32) {
	now := uint32(sdl.GetTicks())
	if g.nextTime == 0 {
		g.nextTime = now + g.Delays[0]
	}
	if now >= g.nextTime {
		g.index = (g.index + 1) % len(g.Frames)
		g.nextTime = now + g.Delays[g.index]
	}
	dst := Phys(g.X, g.Y, g.W, g.H, scale)
	_ = copyTex(r, g.Frames[g.index], nil, &dst)
}

// gifFrames decodes a GIF into fully-composited frames, honouring the disposal
// method of each frame (DisposalBackground clears the previous rect;
// DisposalPrevious restores the canvas). Reused from the Fyne prototype where
// it has a passing test.
func gifFrames(fsys fs.FS, name string) ([]image.Image, []uint32, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()

	g, err := gif.DecodeAll(f)
	if err != nil {
		return nil, nil, err
	}

	bounds := image.Rect(0, 0, g.Config.Width, g.Config.Height)
	base := image.NewNRGBA(bounds)
	frames := make([]image.Image, 0, len(g.Image))
	delays := make([]uint32, 0, len(g.Image))

	var restore *image.NRGBA
	var lastBounds image.Rectangle
	var lastDisposal byte
	for i, src := range g.Image {
		switch lastDisposal {
		case gif.DisposalBackground:
			draw.Draw(base, lastBounds.Intersect(bounds), image.Transparent, image.Point{}, draw.Src)
		case gif.DisposalPrevious:
			if restore != nil {
				draw.Draw(base, bounds, restore, image.Point{}, draw.Src)
			}
		}
		restore = nil
		if g.Disposal[i] == gif.DisposalPrevious {
			restore = cloneNRGBA(base, bounds)
		}
		draw.Draw(base, src.Bounds(), src, src.Bounds().Min, draw.Over)
		frames = append(frames, cloneNRGBA(base, bounds))
		delays = append(delays, uint32(g.Delay[i])*10)
		lastBounds = src.Bounds()
		lastDisposal = g.Disposal[i]
	}
	return frames, delays, nil
}

func cloneNRGBA(src image.Image, bounds image.Rectangle) *image.NRGBA {
	dst := image.NewNRGBA(bounds)
	draw.Draw(dst, bounds, src, image.Point{}, draw.Src)
	return dst
}
