package wizard

import (
	"errors"
	"testing"

	"github.com/jupiterrider/purego-sdl3/sdl"

	"github.com/metalgrid/mxl-linux-launcher/internal/theme"
)

// TestWin7StatusText covers the four-way status decision (and that an error
// wins over applied/active) independently of the SDL texture rebuild.
func TestWin7StatusText(t *testing.T) {
	cases := []struct {
		name            string
		applied, active bool
		errMsg          string
		wantText        string
		wantCol         sdl.Color
	}{
		{"error wins", false, true, "boom", "win7 failed: boom", theme.Red},
		{"error overrides applied", true, false, "oops", "win7 failed: oops", theme.Red},
		{"applied", true, false, "", "Windows 7 applied.", theme.Green},
		{"active in flight", false, true, "", "Applying win7…", theme.Grey},
		{"idle default", false, false, "", "Windows 7 not applied yet.", theme.Grey},
	}
	for _, tc := range cases {
		gotText, gotCol := win7StatusText(tc.applied, tc.active, tc.errMsg)
		if gotText != tc.wantText {
			t.Errorf("%s: text = %q, want %q", tc.name, gotText, tc.wantText)
		}
		if gotCol != tc.wantCol {
			t.Errorf("%s: col = %+v, want %+v", tc.name, gotCol, tc.wantCol)
		}
	}
}

// TestWin7SyncStatusRetry exercises syncStatus's payload/retry lifecycle
// without SDL by overriding the rebuild seam and driving outcomes through
// finishApply (the apply goroutine's completion entry point). It guards
// against the original bug: dirty was cleared before the rebuild, so a failed
// rasterize left dirty false and the "next Body() retries" contract was
// silently broken.
func TestWin7SyncStatusRetry(t *testing.T) {
	newStep := func(rebuild func(string, sdl.Color) error) *Win7Step {
		return &Win7Step{rebuild: rebuild}
	}

	t.Run("failed rebuild re-arms for next Body", func(t *testing.T) {
		var calls int
		s := newStep(func(string, sdl.Color) error { calls++; return errors.New("rasterize failed") })
		s.finishApply(nil)

		s.syncStatus()
		s.syncStatus() // no new payload: this only rebuilds if the retry re-armed

		if calls != 2 {
			t.Fatalf("rebuild called %d times, want 2: a failed rebuild must be retried by the next Body", calls)
		}
	})

	t.Run("failed rebuild does not clobber goroutine state", func(t *testing.T) {
		var texts []string
		s := newStep(func(text string, _ sdl.Color) error {
			texts = append(texts, text)
			return errors.New("nope")
		})
		s.finishApply(nil)

		s.syncStatus()
		s.syncStatus() // retry re-armed by the failure above

		if !s.CanAdvance() {
			t.Error("applied must be preserved (control state untouched by the rasterize failure)")
		}
		if len(texts) != 2 || texts[0] != "Windows 7 applied." || texts[1] != texts[0] {
			t.Errorf("rebuild texts = %v, want the applied line retained across failed retries", texts)
		}
	})

	t.Run("successful rebuild disarms the retry", func(t *testing.T) {
		var calls int
		s := newStep(func(string, sdl.Color) error { calls++; return nil })
		s.finishApply(nil)

		s.syncStatus()
		s.syncStatus() // payload consumed and retry disarmed: nothing left to build

		if calls != 1 {
			t.Errorf("rebuild called %d times, want 1", calls)
		}
	})

	t.Run("clean state skips rebuild", func(t *testing.T) {
		var calls int
		s := newStep(func(string, sdl.Color) error { calls++; return nil })

		s.syncStatus() // no payload ever sent, no retry armed

		if calls != 0 {
			t.Errorf("rebuild called %d times, want 0 when nothing is pending", calls)
		}
	})

	t.Run("retry stays armed across repeated failures", func(t *testing.T) {
		var calls int
		s := newStep(func(string, sdl.Color) error { calls++; return errors.New("still broken") })
		s.finishApply(nil)

		s.syncStatus()
		s.syncStatus()
		s.syncStatus()

		if calls != 3 {
			t.Fatalf("rebuild called %d times, want 3: the retry must stay armed while rebuilds keep failing", calls)
		}
	})

	t.Run("fresh payload wins over the armed retry", func(t *testing.T) {
		var texts []string
		fail := true
		s := newStep(func(text string, _ sdl.Color) error {
			texts = append(texts, text)
			if fail {
				return errors.New("rasterize failed")
			}
			return nil
		})
		s.finishApply(nil) // applied; rebuild fails, retry armed with it
		s.syncStatus()
		fail = false
		s.finishApply(errors.New("boom")) // newer outcome pending
		s.syncStatus()                    // must drain and render the NEW state, not the armed retry

		if len(texts) != 2 || texts[1] != "win7 failed: boom" {
			t.Fatalf("rebuild texts = %v, want the fresh payload's %q to win over the armed retry", texts, "win7 failed: boom")
		}
	})

	t.Run("failed apply keeps control and text consistent", func(t *testing.T) {
		var texts []string
		s := newStep(func(text string, _ sdl.Color) error {
			texts = append(texts, text)
			return nil
		})
		s.finishApply(errors.New("boom"))
		s.syncStatus()

		if len(texts) != 1 || texts[0] != "win7 failed: boom" {
			t.Fatalf("rebuild texts = %v, want the failure line", texts)
		}
		if s.CanAdvance() {
			t.Error("failed apply must keep the step gated")
		}
	})
}
