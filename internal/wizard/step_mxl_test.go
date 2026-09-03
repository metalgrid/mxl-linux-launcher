package wizard

import (
	"errors"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/metalgrid/mxl-linux-launcher/pkg/uui"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
)

func TestMedianXLStatusText(t *testing.T) {
	cases := []struct {
		name string
		in   medianXLStatus
		want string
	}{
		{"installing overrides all", medianXLStatus{active: true, errMsg: "boom", installed: true}, "Installing Median XL…"},
		{"error", medianXLStatus{errMsg: "boom"}, "Error: boom"},
		{"fetching", medianXLStatus{fetching: true}, "Checking for updates…"},
		{"installed with version", medianXLStatus{installed: true, version: "2.13.5"}, "Median XL installed (2.13.5)"},
		{"installed no version", medianXLStatus{installed: true}, "Median XL installed"},
		{"not installed, latest known", medianXLStatus{latestTag: "2.13.5"}, "Median XL not installed (latest: 2.13.5)"},
		{"not installed, unknown", medianXLStatus{}, "Median XL not installed"},
	}
	for _, tc := range cases {
		if got := medianXLStatusText(tc.in); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// desiredStatusText must not race with the fetch/install goroutines that write
// manifest, version, and the active flags under the step mutex. The manifest
// pointer and MXLVersion are the fields that used to be read unlocked.
func TestMedianXLStepDesiredStatusTextNoRace(t *testing.T) {
	s := &MedianXLStep{st: &SetupState{}} // empty MedianXLDir: IsValidMedianXL is a fast no

	var stop atomic.Bool
	go func() {
		for !stop.Load() {
			s.mu.Lock()
			s.manifest = &launcher.Manifest{Tag: "9.9.9"}
			s.st.MXLVersion = "9.9.9"
			s.active = true
			s.errMsg = ""
			s.mu.Unlock()

			s.mu.Lock()
			s.manifest = nil
			s.st.MXLVersion = ""
			s.active = false
			s.errMsg = "fetch failed"
			s.mu.Unlock()
		}
	}()
	var n int
	for i := 0; i < 100000; i++ {
		n += len(s.desiredStatusText())
		if i%1024 == 0 {
			runtime.Gosched()
		}
	}
	stop.Store(true)
	if n < 0 {
		t.Fatal("unreachable")
	}
}

// TestMedianXLRefreshStatusLabelSafeSwap guards the build-before-destroy contract
// for the wizard's MXL status line: a failed rasterize must leave the prior
// label texture in place and statusText stale so the next Body() retries, and a
// successful rebuild swaps the texture and commits statusText. The rebuild seam
// stands in for the SDL renderer so the swap/retry lifecycle is exercised
// without SDL. Mirrors the win7 syncStatus and d2gl syncStatus guarantees.
func TestMedianXLRefreshStatusLabelSafeSwap(t *testing.T) {
	// With an empty SetupState and no goroutine state, desiredStatusText yields
	// the not-installed default; pin it via the pure helper so the test tracks
	// the real default rather than a hard-coded literal.
	want := medianXLStatusText(medianXLStatus{})
	newStep := func(rebuild func(string) (*sdl.Texture, error)) *MedianXLStep {
		return &MedianXLStep{
			st:          &SetupState{}, // empty MedianXLDir => not installed
			statusLabel: &uui.Label{},
			rebuild:     rebuild,
		}
	}

	t.Run("failed rebuild leaves statusText stale and retains texture", func(t *testing.T) {
		prior := &sdl.Texture{}
		s := newStep(func(string) (*sdl.Texture, error) { return nil, errors.New("rasterize failed") })
		s.statusText = "old"
		s.statusLabel.Tex = prior

		s.refreshStatusLabel()

		if s.statusText != "old" {
			t.Fatalf("statusText = %q, want %q (must stay stale so Body() retries)", s.statusText, "old")
		}
		if s.statusLabel.Tex != prior {
			t.Fatal("prior statusLabel.Tex must be retained on failure")
		}
		if s.statusErr == nil {
			t.Fatal("statusErr must be retained after a failed rebuild")
		}
	})

	t.Run("successful rebuild swaps texture and commits statusText", func(t *testing.T) {
		fresh := &sdl.Texture{}
		s := newStep(func(string) (*sdl.Texture, error) { return fresh, nil })
		s.statusText = "old"
		s.statusLabel.Tex = &sdl.Texture{}

		s.refreshStatusLabel()

		if s.statusText != want {
			t.Fatalf("statusText = %q, want %q", s.statusText, want)
		}
		if s.statusLabel.Tex != fresh {
			t.Fatal("statusLabel.Tex must be swapped to the fresh texture")
		}
		if s.statusErr != nil {
			t.Fatalf("statusErr = %v, want nil after success", s.statusErr)
		}
	})

	t.Run("unchanged text skips rebuild", func(t *testing.T) {
		var calls int
		s := newStep(func(string) (*sdl.Texture, error) { calls++; return &sdl.Texture{}, nil })
		s.statusText = want // already current

		s.refreshStatusLabel()

		if calls != 0 {
			t.Fatalf("rebuild called %d times, want 0 when text unchanged", calls)
		}
	})

	t.Run("failure then success retries because statusText stayed stale", func(t *testing.T) {
		var calls int
		s := newStep(func(string) (*sdl.Texture, error) {
			calls++
			if calls == 1 {
				return nil, errors.New("transient")
			}
			return &sdl.Texture{}, nil
		})
		s.statusText = "old"

		s.refreshStatusLabel() // fails: statusText stays "old"
		s.refreshStatusLabel() // succeeds

		if calls != 2 {
			t.Fatalf("rebuild called %d times, want 2 (failure must not suppress retry)", calls)
		}
		if s.statusText != want {
			t.Fatalf("statusText = %q, want %q after recovery", s.statusText, want)
		}
		if s.statusErr != nil {
			t.Fatalf("statusErr = %v, want nil after recovery", s.statusErr)
		}
	})
}
