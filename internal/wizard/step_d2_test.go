package wizard

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/metalgrid/mxl-linux-launcher/pkg/uui"
)

// mkValidD2 creates a temp directory that looks like a valid Diablo II install
// (Diablo II.exe + d2exp.mpq, the markers IsValidDiabloII checks for).
func mkValidD2(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range []string{"Diablo II.exe", "d2exp.mpq"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil {
			t.Fatalf("write %s: %v", f, err)
		}
	}
	return dir
}

// TestDiabloIIApplyValidationValidToInvalid is the regression for the bug where
// revalidate only wrote SetupState on a valid path, leaving a stale DiabloIIDir
// (and derived MedianXLDir) in place after the user edited the input to an
// invalid value. CanAdvance must therefore reject a valid->invalid transition.
func TestDiabloIIApplyValidationValidToInvalid(t *testing.T) {
	valid := mkValidD2(t)
	invalid := filepath.Join(valid, "does-not-exist") // missing marker files

	s := &DiabloIIStep{st: &SetupState{}}

	// User enters a valid install: state is committed and advance is allowed.
	if st := s.applyValidation(valid); st != uui.StatusOK {
		t.Fatalf("valid: status = %v, want OK", st)
	}
	if s.st.DiabloIIDir != valid {
		t.Errorf("valid: DiabloIIDir = %q, want %q", s.st.DiabloIIDir, valid)
	}
	if want := medianXLDirFor(valid); s.st.MedianXLDir != want {
		t.Errorf("valid: MedianXLDir = %q, want %q", s.st.MedianXLDir, want)
	}
	if !s.CanAdvance() {
		t.Fatalf("valid: CanAdvance = false, want true")
	}

	// User edits the field to an invalid path: state must flip so CanAdvance
	// rejects it. This is the regression — previously DiabloIIDir stayed valid.
	if st := s.applyValidation(invalid); st != uui.StatusBad {
		t.Fatalf("invalid: status = %v, want Bad", st)
	}
	if s.st.DiabloIIDir != invalid {
		t.Errorf("invalid: DiabloIIDir = %q, want %q (synced to input)", s.st.DiabloIIDir, invalid)
	}
	if s.st.MedianXLDir != "" {
		t.Errorf("invalid: MedianXLDir = %q, want empty", s.st.MedianXLDir)
	}
	if s.CanAdvance() {
		t.Fatalf("invalid: CanAdvance = true, want false (valid->invalid regression)")
	}

	// And recovering: editing back to a valid path restores advance.
	if st := s.applyValidation(valid); st != uui.StatusOK {
		t.Fatalf("re-valid: status = %v, want OK", st)
	}
	if !s.CanAdvance() {
		t.Fatalf("re-valid: CanAdvance = false, want true")
	}
}

// TestDiabloIIApplyValidationEmptyInput covers the initial/blank case: an empty
// path must not advance and must not seed a Median XL folder.
func TestDiabloIIApplyValidationEmptyInput(t *testing.T) {
	s := &DiabloIIStep{st: &SetupState{}}
	if st := s.applyValidation(""); st != uui.StatusBad {
		t.Fatalf("empty: status = %v, want Bad", st)
	}
	if s.st.DiabloIIDir != "" {
		t.Errorf("empty: DiabloIIDir = %q, want empty", s.st.DiabloIIDir)
	}
	if s.st.MedianXLDir != "" {
		t.Errorf("empty: MedianXLDir = %q, want empty", s.st.MedianXLDir)
	}
	if s.CanAdvance() {
		t.Fatalf("empty: CanAdvance = true, want false")
	}
}

// Rescan must locate the install off the event thread and land the result in
// state via the Body drain.
func TestDiabloIIStepRescanAppliesFoundPath(t *testing.T) {
	found := mkValidD2(t)
	s := &DiabloIIStep{
		ctx:   t.Context(),
		st:    &SetupState{WinePrefix: "/fake/pfx"},
		input: &uui.TextInput{},
	}
	s.findD2 = func(ctx context.Context, prefix string) (string, error) {
		if prefix != "/fake/pfx" {
			t.Errorf("findD2 prefix = %q, want the configured prefix", prefix)
		}
		return found, nil
	}

	release := make(chan struct{})
	held := s.findD2
	s.findD2 = func(ctx context.Context, prefix string) (string, error) {
		<-release
		return held(ctx, prefix)
	}

	s.startRescan()
	if active, _, label := s.Progress(); !active || label != "Scanning for Diablo II…" {
		t.Fatalf("Progress = (%v,%q) mid-scan, want active scanning", active, label)
	}
	close(release)

	waitFor(t, "scan completion", func() bool {
		active, _, _ := s.Progress() // control view of the scan state
		return !active
	})
	s.Body() // drain: applies the found path to input + state

	if got := s.input.Text; got != found {
		t.Errorf("input.Text = %q, want %q", got, found)
	}
	if s.st.DiabloIIDir != found || !s.CanAdvance() {
		t.Errorf("state = %q CanAdvance=%v, want committed valid install", s.st.DiabloIIDir, s.CanAdvance())
	}
	active, _, _ := s.Progress()
	if active {
		t.Error("Progress still active after scan finished")
	}
}

// TestDiabloIIRetainsPostInstallRescan is the regression for the lost-rescan
// interleaving: the file-picker completion can start an install while a
// registry scan is still active, and that installer may finish before the
// scan does. The installer drain cannot start the required post-install scan
// (the in-flight scan's result predates the install), so its intent is parked
// and honored only after the stale payload drains. This pins the ordering
// where it is externally observable — installer completion first, stale scan
// payload second, pending post-install rescan third — phase by phase. (It
// replaces TestDiabloIIBothMailboxesPending: within a single Body the two
// drains are observably commutative, so this cross-Body interleaving is the
// one where drain order has consequences.)
func TestDiabloIIRetainsPostInstallRescan(t *testing.T) {
	stale, fresh := mkValidD2(t), mkValidD2(t)

	s := &DiabloIIStep{
		ctx:   t.Context(),
		st:    &SetupState{WinePrefix: "/fake/pfx"},
		input: &uui.TextInput{},
	}

	// Each scan blocks inside findD2 until the test releases it: scan #1
	// reports the stale pre-install path, scan #2 the fresh one. The step's
	// one-scan-at-a-time guard plus the scanDone send/drain handshake order
	// the counter across the two goroutines.
	scans := 0
	started := make(chan int, 2) // scan number, signaled at findD2 entry
	release1 := make(chan struct{})
	release2 := make(chan struct{})
	s.findD2 = func(context.Context, string) (string, error) {
		scans++
		n := scans
		started <- n
		if n == 1 {
			<-release1
			return stale, nil
		}
		<-release2
		return fresh, nil
	}

	// A registry scan is in flight (blocked inside findD2) when the installer
	// finishes: the file-picker completion can start an install during a scan.
	s.startRescan()
	if n := <-started; n != 1 {
		t.Fatalf("first findD2 call = scan #%d, want 1", n)
	}
	s.installDone.Send(installResult{})

	// Installer completion first: Body drains it while scan #1 is still
	// active, so no scan may be kicked yet — the intent must be parked, not
	// lost. A second scan can only come from Body, which has returned.
	s.Body()
	if !s.rescanPending {
		t.Fatal("installer completion while a scan is active did not retain the post-install rescan")
	}
	select {
	case <-started:
		t.Fatal("a second scan started while the first was still in flight")
	default:
	}

	// Stale scan payload second: scan #1 completes with its pre-install
	// result; the Body that applies it must consume the parked intent and
	// start the post-install rescan.
	close(release1)
	waitFor(t, "scan #1 completion", func() bool {
		active, _, _ := s.Progress()
		return !active
	})
	s.Body()
	if got := s.input.Text; got != stale {
		t.Fatalf("input.Text = %q, want the stale scan payload applied before the pending rescan", got)
	}
	if s.rescanPending {
		t.Fatal("draining the stale scan payload did not consume the pending rescan intent")
	}
	select {
	case n := <-started:
		if n != 2 {
			t.Fatalf("post-install rescan ran as scan #%d, want 2", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pending post-install rescan was lost: no second scan started after the stale payload drained")
	}

	// Then the retained scan's fresh result becomes the applied path.
	close(release2)
	waitFor(t, "post-install rescan completion", func() bool {
		active, _, _ := s.Progress()
		return !active
	})
	s.Body()
	if got := s.input.Text; got != fresh {
		t.Errorf("input.Text = %q, want the retained rescan's fresh result %q", got, fresh)
	}
	if s.st.DiabloIIDir != fresh || !s.CanAdvance() {
		t.Errorf("state = %q CanAdvance=%v, want the retained rescan's install committed", s.st.DiabloIIDir, s.CanAdvance())
	}
}
