package wizard

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"

	"github.com/metalgrid/mxl-linux-launcher/pkg/uui"

	"github.com/metalgrid/mxl-linux-launcher/internal/theme"
)

// TestWineStatusLine covers the err/ok branch of the wine step's status line
// independently of the SDL texture rebuild and the wine --version probe.
func TestWineStatusLine(t *testing.T) {
	t.Run("detected", func(t *testing.T) {
		gotText, gotCol := wineStatusLine("wine-9.0", nil)
		if gotText != "Detected: wine-9.0" {
			t.Errorf("text = %q, want %q", gotText, "Detected: wine-9.0")
		}
		if gotCol != theme.Grey {
			t.Errorf("col = %+v, want %+v", gotCol, theme.Grey)
		}
	})
	t.Run("error", func(t *testing.T) {
		gotText, gotCol := wineStatusLine("", errors.New("exec: not found"))
		if gotText != "wine not found: exec: not found" {
			t.Errorf("text = %q, want %q", gotText, "wine not found: exec: not found")
		}
		if gotCol != theme.Red {
			t.Errorf("col = %+v, want %+v", gotCol, theme.Red)
		}
	})
	// A detected version still renders as detected even when below the minimum;
	// the low-version warning is a separate texture chosen by refresh, not here.
	t.Run("old version still detected", func(t *testing.T) {
		gotText, _ := wineStatusLine("wine-7.0", nil)
		if want := "Detected: wine-7.0"; gotText != want {
			t.Errorf("text = %q, want %q", gotText, want)
		}
	})
}

// waitFor polls cond until it holds or the deadline passes.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// The wine probe must run off the event thread: Enter reports progress while
// probing and gates navigation, then applies the result through Body.
func TestWineVersionStepProbesAsynchronously(t *testing.T) {
	s := &WineVersionStep{app: &uui.App{}, smallF: &ttf.Font{}, ctx: context.Background()}
	if s.CanAdvance() {
		t.Fatal("fresh step allows advancing before any probe ran")
	}

	release := make(chan struct{})
	s.probe = func(context.Context) (string, string, bool, error) {
		<-release
		return "wine-11.12", "11.12", false, nil
	}
	s.Enter()

	active, _, label := s.Progress()
	if !active || label != "Detecting wine…" {
		t.Fatalf("Progress = (%v,%q) mid-probe, want active detection", active, label)
	}
	if s.CanAdvance() {
		t.Fatal("CanAdvance = true while the probe is still running")
	}
	close(release)

	waitFor(t, "probe completion", s.CanAdvance) // flips once probed successfully

	var texts []string
	s.makeTex = func(text string, col sdl.Color) (*sdl.Texture, error) {
		texts = append(texts, text)
		return &sdl.Texture{}, nil
	}
	if got := len(s.Body()); got != 1 {
		t.Fatalf("Body widgets = %d, want status only (no warning)", got)
	}
	if len(texts) == 0 || texts[0] != "Detected: wine-11.12" {
		t.Errorf("rendered %v, want the detected line", texts)
	}
	if s.warn != nil {
		t.Error("warning rendered for a recent-enough wine")
	}
}

// A below-minimum wine still gates navigation but renders the warning line.
func TestWineVersionStepWarnsOnOldWine(t *testing.T) {
	s := &WineVersionStep{app: &uui.App{}, smallF: &ttf.Font{}, ctx: context.Background()}
	s.setProbeResult("wine-7.0", "7.0", false, nil)

	var warned bool
	s.makeTex = func(text string, col sdl.Color) (*sdl.Texture, error) {
		if strings.Contains(text, "Warning:") {
			warned = true
		}
		return &sdl.Texture{}, nil
	}
	s.Body()

	if !warned {
		t.Error("old wine did not render the low-version warning")
	}
	if !s.CanAdvance() {
		t.Error("old wine must warn but still allow advancing (the gate is on detection errors, not age)")
	}
	if s.warn == nil {
		t.Error("warn label not created for old wine")
	}
}

// A failed probe blocks navigation and shows the failure.
func TestWineVersionStepFailedProbe(t *testing.T) {
	s := &WineVersionStep{app: &uui.App{}, smallF: &ttf.Font{}, ctx: context.Background()}
	s.setProbeResult("", "", false, errors.New("exec not found"))

	var texts []string
	s.makeTex = func(text string, col sdl.Color) (*sdl.Texture, error) {
		texts = append(texts, text)
		return &sdl.Texture{}, nil
	}
	s.Body()
	if len(texts) == 0 || !strings.Contains(texts[0], "wine not found") {
		t.Errorf("rendered %v, want the not-found line", texts)
	}
	if s.CanAdvance() {
		t.Error("failed probe allowed advancing")
	}
}

// TestWineControlSnapshotTracksPayload pins the step_wine control-state
// invariant: CanAdvance reads a mutex-guarded control snapshot that is
// updated in the same critical section as the payload Send, so it never sees
// torn or stale control state relative to the drained payload — the gate
// flips the moment a probe lands (before Body drains it), a failure blocks
// before and after the drain, and a re-armed probe blocks again immediately.
func TestWineControlSnapshotTracksPayload(t *testing.T) {
	s := &WineVersionStep{ctx: t.Context(), app: &uui.App{}, smallF: &ttf.Font{}}
	s.makeTex = func(string, sdl.Color) (*sdl.Texture, error) { return &sdl.Texture{}, nil }

	if s.CanAdvance() {
		t.Fatal("fresh step: nothing probed yet")
	}

	// A failed probe blocks advancing both before and after Body drains it.
	s.setProbeResult("", "", false, errors.New("exec not found"))
	if s.CanAdvance() {
		t.Fatal("failed probe must block advancing before Body drains it")
	}
	s.Body()
	if s.CanAdvance() {
		t.Fatal("failed probe must still block after Body drained it")
	}

	// A successful probe flips the gate as soon as it lands — the control
	// snapshot is live, not derived from a Body drain — and draining must not
	// regress it.
	s.setProbeResult("wine-11.12", "11.12", false, nil)
	if !s.CanAdvance() {
		t.Fatal("successful probe must allow advancing as soon as it lands, before Body drains it")
	}
	s.Body()
	if !s.CanAdvance() {
		t.Fatal("draining the success payload must not regress the control state")
	}

	// Re-entering re-probes: control must flip to probing immediately — even
	// though the mailbox is empty — proving the snapshot is never stale
	// relative to a drained payload.
	release := make(chan struct{})
	s.probe = func(context.Context) (string, string, bool, error) {
		<-release
		return "wine-11.12", "11.12", false, nil
	}
	s.Enter()
	if s.CanAdvance() {
		t.Fatal("probe in flight must block advancing")
	}
	if active, _, label := s.Progress(); !active || label != "Detecting wine…" {
		t.Fatalf("Progress = (%v,%q), want an active re-probe", active, label)
	}
	close(release)
	waitFor(t, "re-probe completion", s.CanAdvance)
}
