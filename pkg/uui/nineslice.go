package uui

import (
	"fmt"
	"io/fs"
	"math"

	"github.com/jupiterrider/purego-sdl3/img"
	"github.com/jupiterrider/purego-sdl3/sdl"
)

// NineSliceInsets defines the fixed borders of a nine-slice atlas in source
// image pixels. The area between the borders is stretched to fill the target;
// corners retain their shape and edges stretch along one axis only.
type NineSliceInsets struct {
	Left, Top, Right, Bottom int32
}

// NineSlice is a texture split into a 3x3 grid for drawing resizable panels.
// Insets are measured in source image pixels and become design-space border
// sizes when Draw applies the display scale.
type NineSlice struct {
	resource *nineSliceResource
	source   sdl.Rect
	insets   NineSliceInsets
	density  float32
}

type nineSliceResource struct {
	tex   *sdl.Texture
	owned bool
}

// NewNineSlice wraps a whole texture as a 1x-density nine-slice asset. The
// caller retains ownership of tex. The asset's geometry is immutable after
// creation.
func NewNineSlice(tex *sdl.Texture, insets NineSliceInsets) (*NineSlice, error) {
	if tex == nil {
		return nil, fmt.Errorf("nine-slice texture is nil")
	}
	w, h := texSize(tex)
	return newNineSlice(tex, false, w, h, sdl.Rect{W: w, H: h}, insets, 1)
}

// NewNineSliceRegion wraps one region of an existing texture. Density is the
// number of source pixels per design pixel (for example, 2 for a @2x atlas).
// The caller retains ownership of tex.
func NewNineSliceRegion(tex *sdl.Texture, source sdl.Rect, insets NineSliceInsets, density float32) (*NineSlice, error) {
	if tex == nil {
		return nil, fmt.Errorf("nine-slice texture is nil")
	}
	w, h := texSize(tex)
	return newNineSlice(tex, false, w, h, source, insets, density)
}

func newNineSlice(tex *sdl.Texture, owned bool, texW, texH int32, source sdl.Rect, insets NineSliceInsets, density float32) (*NineSlice, error) {
	if source.X < 0 || source.Y < 0 || source.W <= 0 || source.H <= 0 || source.X > texW-source.W || source.Y > texH-source.H {
		return nil, fmt.Errorf("nine-slice source (%d,%d %dx%d) exceeds texture size %dx%d", source.X, source.Y, source.W, source.H, texW, texH)
	}
	if density <= 0 || math.IsNaN(float64(density)) || math.IsInf(float64(density), 0) {
		return nil, fmt.Errorf("nine-slice density must be finite and positive")
	}
	if err := validateNineSlice(source.W, source.H, insets); err != nil {
		return nil, err
	}
	return &NineSlice{
		resource: &nineSliceResource{tex: tex, owned: owned},
		source:   source,
		insets:   insets,
		density:  density,
	}, nil
}

// LoadNineSlice loads a whole 1x-density image from fsys. The returned asset
// owns its texture; call Close before destroying the SDL renderer.
func LoadNineSlice(r *sdl.Renderer, fsys fs.FS, name string, insets NineSliceInsets) (*NineSlice, error) {
	return loadNineSlice(r, fsys, name, sdl.Rect{}, insets, 1)
}

// LoadNineSliceRegion loads an image and uses one region as a nine-slice.
// Density is the number of source pixels per design pixel. Each call owns an
// independent texture, allowing state assets from one atlas to close safely.
func LoadNineSliceRegion(r *sdl.Renderer, fsys fs.FS, name string, source sdl.Rect, insets NineSliceInsets, density float32) (*NineSlice, error) {
	return loadNineSlice(r, fsys, name, source, insets, density)
}

func loadNineSlice(r *sdl.Renderer, fsys fs.FS, name string, source sdl.Rect, insets NineSliceInsets, density float32) (*NineSlice, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, fmt.Errorf("load nine-slice %s: %w", name, err)
	}
	rw := sdl.IOFromMem(data)
	tex := img.LoadTextureIO(r, rw, true)
	if tex == nil {
		return nil, fmt.Errorf("load nine-slice %s: %s", name, sdl.GetError())
	}
	w, h := texSize(tex)
	if source.W == 0 && source.H == 0 {
		source = sdl.Rect{W: w, H: h}
	}
	n, err := newNineSlice(tex, true, w, h, source, insets, density)
	if err != nil {
		sdl.DestroyTexture(tex)
		return nil, fmt.Errorf("load nine-slice %s: %w", name, err)
	}
	return n, nil
}

// Close releases a texture created by LoadNineSlice and makes the asset
// unusable. It is safe to call more than once and also invalidates value copies
// of the asset. For NewNineSlice assets, the caller-owned texture is untouched.
func (n *NineSlice) Close() {
	if n == nil || n.resource == nil || n.resource.tex == nil {
		return
	}
	if n.resource.owned {
		sdl.DestroyTexture(n.resource.tex)
	}
	n.resource.tex = nil
}

func (n *NineSlice) usable() bool {
	return n != nil && n.resource != nil && n.resource.tex != nil && n.source.W > 0 && n.source.H > 0 && n.density > 0
}

// Draw renders the asset into a design-space rectangle. If the target is
// smaller than its fixed borders, opposing borders are reduced proportionally
// so tiles never overlap or draw outside the target.
func (n *NineSlice) Draw(r *sdl.Renderer, dst sdl.Rect, scale float32) {
	if !n.usable() || dst.W <= 0 || dst.H <= 0 || scale <= 0 {
		return
	}
	for _, tile := range nineSliceTiles(n.source, n.insets, Phys(dst.X, dst.Y, dst.W, dst.H, scale), scale/n.density) {
		_ = copyTex(r, n.resource.tex, &tile.src, &tile.dst)
	}
}

type nineSliceTile struct {
	src sdl.Rect
	dst sdl.Rect
}

func validateNineSlice(w, h int32, insets NineSliceInsets) error {
	if w <= 0 || h <= 0 {
		return fmt.Errorf("nine-slice texture has invalid size %dx%d", w, h)
	}
	if insets.Left < 0 || insets.Top < 0 || insets.Right < 0 || insets.Bottom < 0 {
		return fmt.Errorf("nine-slice insets must not be negative")
	}
	if insets.Left+insets.Right >= w {
		return fmt.Errorf("nine-slice horizontal insets %d leave no center in texture width %d", insets.Left+insets.Right, w)
	}
	if insets.Top+insets.Bottom >= h {
		return fmt.Errorf("nine-slice vertical insets %d leave no center in texture height %d", insets.Top+insets.Bottom, h)
	}
	return nil
}

func nineSliceTiles(source sdl.Rect, insets NineSliceInsets, dst sdl.Rect, borderScale float32) []nineSliceTile {
	srcW := [3]int32{insets.Left, source.W - insets.Left - insets.Right, insets.Right}
	srcH := [3]int32{insets.Top, source.H - insets.Top - insets.Bottom, insets.Bottom}

	left := int32(float32(insets.Left) * borderScale)
	right := int32(float32(insets.Right) * borderScale)
	top := int32(float32(insets.Top) * borderScale)
	bottom := int32(float32(insets.Bottom) * borderScale)
	left, right = fitNineSliceBorders(left, right, dst.W)
	top, bottom = fitNineSliceBorders(top, bottom, dst.H)
	dstW := [3]int32{left, dst.W - left - right, right}
	dstH := [3]int32{top, dst.H - top - bottom, bottom}

	srcX := [3]int32{source.X, source.X + srcW[0], source.X + srcW[0] + srcW[1]}
	srcY := [3]int32{source.Y, source.Y + srcH[0], source.Y + srcH[0] + srcH[1]}
	dstX := [3]int32{dst.X, dst.X + dstW[0], dst.X + dstW[0] + dstW[1]}
	dstY := [3]int32{dst.Y, dst.Y + dstH[0], dst.Y + dstH[0] + dstH[1]}

	tiles := make([]nineSliceTile, 0, 9)
	for row := 0; row < 3; row++ {
		for col := 0; col < 3; col++ {
			if srcW[col] == 0 || srcH[row] == 0 || dstW[col] == 0 || dstH[row] == 0 {
				continue
			}
			tiles = append(tiles, nineSliceTile{
				src: sdl.Rect{X: srcX[col], Y: srcY[row], W: srcW[col], H: srcH[row]},
				dst: sdl.Rect{X: dstX[col], Y: dstY[row], W: dstW[col], H: dstH[row]},
			})
		}
	}
	return tiles
}

func fitNineSliceBorders(first, last, available int32) (int32, int32) {
	if available <= 0 {
		return 0, 0
	}
	total := first + last
	if total <= available || total == 0 {
		return first, last
	}
	first = int32(int64(available) * int64(first) / int64(total))
	return first, available - first
}
