package uui

import (
	"image"
	"image/color"
	"image/gif"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

// TestGifFramesRespectBackgroundDisposal guards the disposal bug we hit in the
// Fyne prototype: a pixel disposed by DisposalBackground must not leak into the
// next frame. Synthetic GIF so it doesn't depend on the binary asset.
func TestGifFramesRespectBackgroundDisposal(t *testing.T) {
	pal := color.Palette{
		color.NRGBA{A: 0},
		color.NRGBA{R: 255, A: 255},
		color.NRGBA{B: 255, A: 255},
	}
	first := image.NewPaletted(image.Rect(0, 0, 4, 4), pal)
	first.SetColorIndex(0, 0, 1)
	second := image.NewPaletted(image.Rect(1, 1, 4, 4), pal)
	second.SetColorIndex(1, 1, 2)

	dir := t.TempDir()
	path := filepath.Join(dir, "disposal.gif")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := gif.EncodeAll(f, &gif.GIF{
		Image:     []*image.Paletted{first, second},
		Delay:     []int{1, 1},
		Disposal:  []byte{gif.DisposalBackground, gif.DisposalNone},
		Config:    image.Config{Width: 4, Height: 4},
		LoopCount: -1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	frames, _, err := gifFrames(os.DirFS(dir), "disposal.gif")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, a := frames[1].At(0, 0).RGBA(); a != 0 {
		t.Fatalf("disposed pixel leaked into next frame")
	}
}

// TestGifFramesLogoDecodes is a smoke test that the real asset decodes to many
// frames — catches regressions in asset path or decoder.
func TestGifFramesLogoDecodes(t *testing.T) {
	fsys := os.DirFS(filepath.Join("..", "assets"))
	if _, err := fs.Stat(fsys, "logo.gif"); err != nil {
		t.Skipf("asset not present: %v", err)
	}
	frames, _, err := gifFrames(fsys, "logo.gif")
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) < 10 {
		t.Fatalf("expected many logo frames, got %d", len(frames))
	}
}

// TestGifFramesMissingFileErrors guards the fs.FS read path: a missing asset
// must surface an error (which LoadAnimatedGIF returns) rather than crash.
func TestGifFramesMissingFileErrors(t *testing.T) {
	if _, _, err := gifFrames(os.DirFS(t.TempDir()), "nope.gif"); err == nil {
		t.Fatal("expected error for missing GIF, got nil")
	}
}

// TestGifFramesCorruptDataErrors guards the decoder path: bytes that are not a
// GIF must surface a decode error.
func TestGifFramesCorruptDataErrors(t *testing.T) {
	fsys := fstest.MapFS{
		"bad.gif": &fstest.MapFile{Data: []byte("not a gif")},
	}
	if _, _, err := gifFrames(fsys, "bad.gif"); err == nil {
		t.Fatal("expected decode error for corrupt GIF, got nil")
	}
}

// TestValidateGIFRejectsEmpty guards the zero-frame/zero-delay case: Draw
// indexes Delays[0] on the first frame, so a GIF that decoded to nothing must
// be rejected at load time rather than panic at draw time.
func TestValidateGIFRejectsEmpty(t *testing.T) {
	for _, tc := range []struct {
		name   string
		frames int
		delays int
	}{
		{"no frames, no delays", 0, 0},
		{"frames but no delays", 1, 0},
		{"delays but no frames", 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frames := make([]image.Image, tc.frames)
			delays := make([]uint32, tc.delays)
			if err := validateGIF(frames, delays); err == nil {
				t.Fatal("expected error for empty GIF, got nil")
			}
		})
	}
}

// TestValidateGIFRejectsMismatch guards the frame/delay count mismatch: Draw
// wraps index via len(Frames) then indexes Delays[index], so a delay slice
// shorter than frames would panic.
func TestValidateGIFRejectsMismatch(t *testing.T) {
	frames := make([]image.Image, 2)
	delays := make([]uint32, 1)
	if err := validateGIF(frames, delays); err == nil {
		t.Fatal("expected error for frame/delay mismatch, got nil")
	}
}

// TestValidateGIFAcceptsValid confirms the happy path is unchanged.
func TestValidateGIFAcceptsValid(t *testing.T) {
	frames := make([]image.Image, 3)
	delays := make([]uint32, 3)
	if err := validateGIF(frames, delays); err != nil {
		t.Fatalf("expected nil error for valid GIF, got %v", err)
	}
}

// TestNormalizeDelaysFloorsZero confirms GIF 0-delay ("as fast as possible") is
// capped to 80ms while real delays pass through unchanged. The < 40 boundary
// itself is left as-is (matches the historical floor).
func TestNormalizeDelaysFloorsZero(t *testing.T) {
	got := normalizeDelays([]uint32{0, 39, 40, 100})
	want := []uint32{80, 80, 40, 100}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("delay[%d] = %d, want %d", i, got[i], want[i])
		}
	}
}

// TestNormalizeDelaysEmpty confirms the empty-input contract (no panic, empty
// result) so LoadAnimatedGIF on a zero-delay slice stays well-defined.
func TestNormalizeDelaysEmpty(t *testing.T) {
	got := normalizeDelays(nil)
	if len(got) != 0 {
		t.Fatalf("expected empty result, got %v", got)
	}
}
