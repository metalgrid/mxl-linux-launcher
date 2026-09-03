package uui

import (
	"errors"
	"testing"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// TestProgressBarSetSafeSwap guards the build-before-destroy contract: a failed
// rasterize must leave the prior label texture in place (not nil) and must not
// commit p.label, so the next Set with the same label retries. The makeTex seam
// stands in for the SDL renderer so the lifecycle is exercised without SDL.
func TestProgressBarSetSafeSwap(t *testing.T) {
	t.Run("failed rebuild retains prior texture and leaves label stale", func(t *testing.T) {
		prior := &sdl.Texture{}
		p := &ProgressBar{
			label:    "old",
			labelTex: prior,
			makeTex:  func(string) (*sdl.Texture, error) { return nil, errors.New("rasterize failed") },
		}

		err := p.Set(nil, 0.5, "new")
		if err == nil {
			t.Fatal("expected error from Set, got nil")
		}
		if p.labelTex != prior {
			t.Fatal("prior labelTex must be retained on failure")
		}
		if p.label != "old" {
			t.Fatalf("label = %q, want %q (must stay stale so the next Set retries)", p.label, "old")
		}
	})

	t.Run("successful rebuild swaps texture and commits label", func(t *testing.T) {
		fresh := &sdl.Texture{}
		p := &ProgressBar{
			label:    "old",
			labelTex: &sdl.Texture{},
			makeTex:  func(string) (*sdl.Texture, error) { return fresh, nil },
		}

		if err := p.Set(nil, 0.5, "new"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if p.labelTex != fresh {
			t.Fatal("labelTex must be swapped to the fresh texture")
		}
		if p.label != "new" {
			t.Fatalf("label = %q, want %q", p.label, "new")
		}
	})

	t.Run("failure then success retries because label stayed stale", func(t *testing.T) {
		var calls int
		p := &ProgressBar{
			label: "old",
			makeTex: func(string) (*sdl.Texture, error) {
				calls++
				if calls == 1 {
					return nil, errors.New("transient")
				}
				return &sdl.Texture{}, nil
			},
		}

		if err := p.Set(nil, 0.1, "new"); err == nil {
			t.Fatal("first Set must fail")
		}
		if err := p.Set(nil, 0.2, "new"); err != nil {
			t.Fatalf("retry must succeed, got %v", err)
		}
		if calls != 2 {
			t.Fatalf("makeTex called %d times, want 2 (failure must not suppress retry)", calls)
		}
		if p.label != "new" {
			t.Fatalf("label = %q, want %q after recovery", p.label, "new")
		}
	})

	t.Run("unchanged label skips rebuild but still updates fraction", func(t *testing.T) {
		var calls int
		p := &ProgressBar{
			label:   "same",
			Frac:    0.1,
			makeTex: func(string) (*sdl.Texture, error) { calls++; return &sdl.Texture{}, nil },
		}

		if err := p.Set(nil, 0.9, "same"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if calls != 0 {
			t.Fatalf("makeTex called %d times, want 0 when label unchanged", calls)
		}
		if p.Frac != 0.9 {
			t.Fatalf("Frac = %v, want 0.9 (must update even when label unchanged)", p.Frac)
		}
	})

	t.Run("empty label clears the texture without invoking the seam", func(t *testing.T) {
		var calls int
		p := &ProgressBar{
			label:    "old",
			labelTex: &sdl.Texture{},
			makeTex:  func(string) (*sdl.Texture, error) { calls++; return &sdl.Texture{}, nil },
		}

		if err := p.Set(nil, 0.5, ""); err != nil {
			t.Fatalf("clearing must not error, got %v", err)
		}
		if calls != 0 {
			t.Fatalf("makeTex called %d times, want 0 (clearing needs no rasterize)", calls)
		}
		if p.label != "" {
			t.Fatalf("label = %q, want empty", p.label)
		}
		if p.labelTex != nil {
			t.Fatal("labelTex must be nil after clearing")
		}
	})

	t.Run("fraction is clamped to [0,1]", func(t *testing.T) {
		p := &ProgressBar{label: "x"}
		_ = p.Set(nil, 1.5, "x")
		if p.Frac != 1 {
			t.Fatalf("Frac = %v, want 1 (clamp high)", p.Frac)
		}
		_ = p.Set(nil, -0.5, "x")
		if p.Frac != 0 {
			t.Fatalf("Frac = %v, want 0 (clamp low)", p.Frac)
		}
	})
}
