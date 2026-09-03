package uui

import (
	"errors"
	"testing"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// TestStatusRowUpdateSafeSwap guards the build-before-destroy contract: a failed
// value rasterize must leave the prior value texture in place (not nil) and must
// not flip the status, so the dot stays consistent with the still-visible text.
// The makeTex seam stands in for the SDL renderer so the lifecycle is exercised
// without SDL.
func TestStatusRowUpdateSafeSwap(t *testing.T) {
	t.Run("failed rebuild retains prior value and does not flip status", func(t *testing.T) {
		prior := &sdl.Texture{}
		s := &StatusRow{
			value:  prior,
			status: StatusOK,
			makeTex: func(string) (*sdl.Texture, error) {
				return nil, errors.New("rasterize failed")
			},
		}

		err := s.Update(nil, nil, "new", StatusBad)
		if err == nil {
			t.Fatal("expected error from Update, got nil")
		}
		if s.value != prior {
			t.Fatal("prior value texture must be retained on failure")
		}
		if s.status != StatusOK {
			t.Fatalf("status = %v, want %v (must not flip on failure)", s.status, StatusOK)
		}
	})

	t.Run("successful rebuild swaps value and flips status", func(t *testing.T) {
		fresh := &sdl.Texture{}
		s := &StatusRow{
			value:  &sdl.Texture{},
			status: StatusUnknown,
			makeTex: func(string) (*sdl.Texture, error) {
				return fresh, nil
			},
		}

		if err := s.Update(nil, nil, "new", StatusOK); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if s.value != fresh {
			t.Fatal("value must be swapped to the fresh texture")
		}
		if s.status != StatusOK {
			t.Fatalf("status = %v, want %v", s.status, StatusOK)
		}
	})

	// Empty value mirrors TextTexture's (nil, nil) result: the value texture is
	// cleared. The status still flips, matching the historical clear behaviour.
	t.Run("empty value clears the value texture and still flips status", func(t *testing.T) {
		s := &StatusRow{
			value:  &sdl.Texture{},
			status: StatusUnknown,
			makeTex: func(v string) (*sdl.Texture, error) {
				if v != "" {
					t.Fatalf("makeTex called with %q, want empty", v)
				}
				return nil, nil
			},
		}

		if err := s.Update(nil, nil, "", StatusBad); err != nil {
			t.Fatalf("clearing must not error, got %v", err)
		}
		if s.value != nil {
			t.Fatal("value must be nil after clearing")
		}
		if s.status != StatusBad {
			t.Fatalf("status = %v, want %v (clear still flips)", s.status, StatusBad)
		}
	})
}
