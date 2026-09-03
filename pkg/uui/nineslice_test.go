package uui

import (
	"math"
	"testing"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

func TestValidateNineSlice(t *testing.T) {
	tests := []struct {
		name    string
		w, h    int32
		insets  NineSliceInsets
		wantErr bool
	}{
		{name: "valid", w: 30, h: 24, insets: NineSliceInsets{Left: 4, Top: 5, Right: 6, Bottom: 7}},
		{name: "zero center", w: 10, h: 12, insets: NineSliceInsets{Left: 4, Top: 5, Right: 6, Bottom: 7}, wantErr: true},
		{name: "invalid size", w: 0, h: 12, wantErr: true},
		{name: "negative inset", w: 30, h: 24, insets: NineSliceInsets{Left: -1}, wantErr: true},
		{name: "too wide", w: 9, h: 24, insets: NineSliceInsets{Left: 4, Right: 6}, wantErr: true},
		{name: "too tall", w: 30, h: 11, insets: NineSliceInsets{Top: 5, Bottom: 7}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateNineSlice(tt.w, tt.h, tt.insets)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateNineSlice() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestNewNineSliceRejectsInvalidRegionOrDensity(t *testing.T) {
	tex := &sdl.Texture{}
	insets := NineSliceInsets{Left: 2, Top: 2, Right: 2, Bottom: 2}
	tests := []struct {
		name    string
		source  sdl.Rect
		density float32
	}{
		{name: "outside texture", source: sdl.Rect{X: 8, Y: 0, W: 4, H: 8}, density: 1},
		{name: "empty source", source: sdl.Rect{}, density: 1},
		{name: "zero density", source: sdl.Rect{W: 8, H: 8}},
		{name: "NaN density", source: sdl.Rect{W: 8, H: 8}, density: float32(math.NaN())},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := newNineSlice(tex, false, 10, 10, tt.source, insets, tt.density); err == nil {
				t.Fatal("newNineSlice() error = nil, want error")
			}
		})
	}
}

func TestNineSliceTiles(t *testing.T) {
	insets := NineSliceInsets{Left: 4, Top: 5, Right: 6, Bottom: 7}
	tiles := nineSliceTiles(sdl.Rect{W: 30, H: 24}, insets, sdl.Rect{X: 100, Y: 200, W: 80, H: 60}, 2)
	if len(tiles) != 9 {
		t.Fatalf("tile count = %d, want 9", len(tiles))
	}

	want := []nineSliceTile{
		{src: sdl.Rect{X: 0, Y: 0, W: 4, H: 5}, dst: sdl.Rect{X: 100, Y: 200, W: 8, H: 10}},
		{src: sdl.Rect{X: 4, Y: 0, W: 20, H: 5}, dst: sdl.Rect{X: 108, Y: 200, W: 60, H: 10}},
		{src: sdl.Rect{X: 24, Y: 0, W: 6, H: 5}, dst: sdl.Rect{X: 168, Y: 200, W: 12, H: 10}},
		{src: sdl.Rect{X: 0, Y: 5, W: 4, H: 12}, dst: sdl.Rect{X: 100, Y: 210, W: 8, H: 36}},
		{src: sdl.Rect{X: 4, Y: 5, W: 20, H: 12}, dst: sdl.Rect{X: 108, Y: 210, W: 60, H: 36}},
		{src: sdl.Rect{X: 24, Y: 5, W: 6, H: 12}, dst: sdl.Rect{X: 168, Y: 210, W: 12, H: 36}},
		{src: sdl.Rect{X: 0, Y: 17, W: 4, H: 7}, dst: sdl.Rect{X: 100, Y: 246, W: 8, H: 14}},
		{src: sdl.Rect{X: 4, Y: 17, W: 20, H: 7}, dst: sdl.Rect{X: 108, Y: 246, W: 60, H: 14}},
		{src: sdl.Rect{X: 24, Y: 17, W: 6, H: 7}, dst: sdl.Rect{X: 168, Y: 246, W: 12, H: 14}},
	}
	for i := range want {
		if tiles[i] != want[i] {
			t.Errorf("tile %d = %+v, want %+v", i, tiles[i], want[i])
		}
	}
}

func TestNineSliceTilesRegionAndDensity(t *testing.T) {
	insets := NineSliceInsets{Left: 44, Top: 29, Right: 44, Bottom: 29}
	tiles := nineSliceTiles(
		sdl.Rect{X: 0, Y: 59, W: 211, H: 59},
		insets,
		sdl.Rect{X: 20, Y: 40, W: 300, H: 64},
		1, // 2x display scale / 2x asset density
	)
	if len(tiles) != 9 {
		t.Fatalf("tile count = %d, want 9", len(tiles))
	}
	if got, want := tiles[0], (nineSliceTile{
		src: sdl.Rect{X: 0, Y: 59, W: 44, H: 29},
		dst: sdl.Rect{X: 20, Y: 40, W: 44, H: 29},
	}); got != want {
		t.Fatalf("top-left tile = %+v, want %+v", got, want)
	}
	if got, want := tiles[8], (nineSliceTile{
		src: sdl.Rect{X: 167, Y: 89, W: 44, H: 29},
		dst: sdl.Rect{X: 276, Y: 75, W: 44, H: 29},
	}); got != want {
		t.Fatalf("bottom-right tile = %+v, want %+v", got, want)
	}
}

func TestNineSliceTilesFractionalScaleCoverTarget(t *testing.T) {
	insets := NineSliceInsets{Left: 4, Top: 5, Right: 6, Bottom: 7}
	dst := sdl.Rect{X: 11, Y: 23, W: 113, H: 59}
	tiles := nineSliceTiles(sdl.Rect{W: 30, H: 24}, insets, dst, 1.25)
	if len(tiles) != 9 {
		t.Fatalf("tile count = %d, want 9", len(tiles))
	}

	var area int32
	for i, tile := range tiles {
		if tile.dst.X < dst.X || tile.dst.Y < dst.Y || tile.dst.X+tile.dst.W > dst.X+dst.W || tile.dst.Y+tile.dst.H > dst.Y+dst.H {
			t.Errorf("tile %d draws outside target: %+v", i, tile.dst)
		}
		area += tile.dst.W * tile.dst.H
	}
	if want := dst.W * dst.H; area != want {
		t.Fatalf("covered area = %d, want %d", area, want)
	}
}

func TestNineSliceTilesFitSmallTarget(t *testing.T) {
	insets := NineSliceInsets{Left: 4, Top: 5, Right: 6, Bottom: 7}
	tiles := nineSliceTiles(sdl.Rect{W: 30, H: 24}, insets, sdl.Rect{X: 10, Y: 20, W: 5, H: 3}, 1)
	if len(tiles) != 4 {
		t.Fatalf("tile count = %d, want 4 visible corners", len(tiles))
	}

	for i, tile := range tiles {
		if tile.dst.W <= 0 || tile.dst.H <= 0 {
			t.Errorf("tile %d has non-positive destination: %+v", i, tile.dst)
		}
		if tile.dst.X < 10 || tile.dst.Y < 20 || tile.dst.X+tile.dst.W > 15 || tile.dst.Y+tile.dst.H > 23 {
			t.Errorf("tile %d draws outside target: %+v", i, tile.dst)
		}
	}
}

func TestButtonSkinAssetSelection(t *testing.T) {
	newAsset := func() *NineSlice {
		n, err := newNineSlice(&sdl.Texture{}, false, 3, 3, sdl.Rect{W: 3, H: 3}, NineSliceInsets{Left: 1, Top: 1, Right: 1, Bottom: 1}, 1)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	normal := newAsset()
	hover := newAsset()
	pressed := newAsset()
	primary := newAsset()
	primaryHover := newAsset()
	primaryPressed := newAsset()
	skin := &ButtonSkin{
		Normal: normal, Hover: hover, Pressed: pressed,
		Primary: primary, PrimaryHover: primaryHover, PrimaryPressed: primaryPressed,
	}

	tests := []struct {
		name                    string
		primary, hover, pressed bool
		want                    *NineSlice
	}{
		{name: "normal", want: normal},
		{name: "hover", hover: true, want: hover},
		{name: "pressed", hover: true, pressed: true, want: pressed},
		{name: "primary", primary: true, want: primary},
		{name: "primary hover", primary: true, hover: true, want: primaryHover},
		{name: "primary pressed", primary: true, hover: true, pressed: true, want: primaryPressed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := skin.asset(tt.primary, tt.hover, tt.pressed); got != tt.want {
				t.Fatalf("asset() = %p, want %p", got, tt.want)
			}
		})
	}

	skin.PrimaryPressed = nil
	if got := skin.asset(true, true, true); got != pressed {
		t.Fatalf("primary-pressed fallback = %p, want pressed %p", got, pressed)
	}
	skin.PrimaryHover = nil
	if got := skin.asset(true, true, false); got != primary {
		t.Fatalf("primary-hover fallback = %p, want primary %p", got, primary)
	}
	skin.Primary = nil
	if got := skin.asset(true, true, false); got != hover {
		t.Fatalf("primary fallback = %p, want hover %p", got, hover)
	}
	if got := (*ButtonSkin)(nil).asset(false, false, false); got != nil {
		t.Fatalf("nil skin asset = %p, want nil", got)
	}

	hover.Close()
	if got := skin.asset(false, true, false); got != normal {
		t.Fatalf("closed hover fallback = %p, want normal %p", got, normal)
	}
	copyOfNormal := *normal
	normal.Close()
	if copyOfNormal.usable() {
		t.Fatal("closing an asset did not invalidate its value copy")
	}
	if got := skin.asset(false, false, false); got != nil {
		t.Fatalf("closed normal asset = %p, want nil", got)
	}
}
