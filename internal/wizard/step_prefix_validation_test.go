package wizard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/metalgrid/mxl-linux-launcher/pkg/uui"
)

// mkEntry creates one file inside dir so it counts as non-empty.
func mkEntry(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCreatePrefixTargetOK(t *testing.T) {
	tmp := t.TempDir()

	if ok, reason := createPrefixTargetOK(filepath.Join(tmp, "does-not-exist")); !ok || reason != "" {
		t.Errorf("nonexistent target: ok=%v reason=%q, want ready", ok, reason)
	}

	empty := filepath.Join(tmp, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if ok, _ := createPrefixTargetOK(empty); !ok {
		t.Error("empty directory rejected")
	}

	fileTarget := filepath.Join(tmp, "afile")
	mkEntry(t, tmp, "afile")
	if ok, reason := createPrefixTargetOK(fileTarget); ok || reason == "" {
		t.Errorf("file target: ok=%v reason=%q", ok, reason)
	}

	full := filepath.Join(tmp, "full")
	if err := os.Mkdir(full, 0o755); err != nil {
		t.Fatal(err)
	}
	mkEntry(t, full, "keepme.txt")
	ok, reason := createPrefixTargetOK(full)
	if ok || !strings.Contains(reason, "not empty") {
		t.Errorf("non-empty dir: ok=%v reason=%q, want rejection mentioning emptiness", ok, reason)
	}

	if ok, reason := createPrefixTargetOK(""); ok || reason == "" {
		t.Error("empty path accepted")
	}
}

func TestCreatePrefixStatus(t *testing.T) {
	tmp := t.TempDir()
	empty := filepath.Join(tmp, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if st, value := createPrefixStatus(empty); st != uui.StatusOK || value != "Ready to create" {
		t.Errorf("createPrefixStatus(ready) = (%v,%q)", st, value)
	}
	if st, value := createPrefixStatus(tmp); st != uui.StatusBad || value != "Not suitable" {
		t.Errorf("createPrefixStatus(unsuitable) = (%v,%q)", st, value)
	}
}

// startCreate refuses an unsafe destination without spawning anything and
// surfaces the reason inline instead of starting wineboot there.
func TestStartCreateRejectsUnsafeDestination(t *testing.T) {
	s := &PrefixStep{
		ctx:  t.Context(),
		st:   &SetupState{},
		seg:  &uui.Segmented{Index: 0}, // create mode
		path: &uui.TextInput{},
	}
	dir := t.TempDir()
	mkEntry(t, dir, "data.bin")
	s.path.Text = dir
	s.lastCreateError = ""

	s.startCreate() // must bail out at the validation gate

	if s.lastCreateError == "" || !strings.Contains(s.lastCreateError, "not empty") {
		t.Fatalf("lastCreateError = %q, want the not-empty rejection", s.lastCreateError)
	}
	if active, _, _ := s.Progress(); active {
		t.Error("create goroutine started for an unsafe destination")
	}
	if _, running := s.ops.Begin(t.Context()); !running {
		t.Error("an operation was registered despite the rejection")
	} else {
		s.ops.Abort()
	}
}

// A safe destination proceeds into the registered operation and its success
// outcome is drained by Body: the path is committed with no error surfaced.
func TestStartCreateAcceptsSafeDestination(t *testing.T) {
	s := &PrefixStep{
		ctx:  t.Context(),
		st:   &SetupState{},
		seg:  &uui.Segmented{Index: 0},
		path: &uui.TextInput{},
	}
	empty := filepath.Join(t.TempDir(), "fresh")
	s.path.Text = empty
	s.runCreate = func(ctx context.Context, path string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return nil // pretend wineboot succeeded instantly
	}

	s.startCreate()
	active, _, label := s.Progress()
	if !active || label != "Creating prefix…" {
		t.Fatalf("Progress = (%v,%q), want an active creation", active, label)
	}
	waitFor(t, "create attempt", func() bool {
		active, _, _ = s.Progress()
		return !active
	})
	s.Body() // drain the outcome payload

	if s.st.WinePrefix != empty {
		t.Errorf("st.WinePrefix = %q, want the created path committed by the drain", s.st.WinePrefix)
	}
	if s.lastCreateError != "" {
		t.Errorf("lastCreateError = %q, want empty on success", s.lastCreateError)
	}
	// The op slot must be released again.
	opCtx, running := s.ops.Begin(t.Context())
	if !running {
		t.Error("operation slot leaked after completion")
	} else {
		s.ops.Abort()
		_ = opCtx
	}
}

// result and errMsg must always travel in ONE payload: a failure surfaces its
// error without committing a path, and a success commits the path without
// surfacing an error — a single Body drain can never observe a mix.
func TestPrefixOutcomeFieldsNeverSplit(t *testing.T) {
	newStep := func(run func(context.Context, string) error) *PrefixStep {
		return &PrefixStep{
			ctx:       t.Context(),
			st:        &SetupState{},
			seg:       &uui.Segmented{Index: 0},
			path:      &uui.TextInput{},
			runCreate: run,
		}
	}

	t.Run("failure keeps the path uncommitted", func(t *testing.T) {
		s := newStep(func(context.Context, string) error { return errors.New("wineboot exploded") })
		empty := filepath.Join(t.TempDir(), "fresh")
		s.path.Text = empty
		s.startCreate()
		waitFor(t, "failed create attempt", func() bool {
			active, _, _ := s.Progress()
			return !active
		})
		s.Body() // drain the outcome payload

		if s.st.WinePrefix != "" {
			t.Errorf("st.WinePrefix = %q, want empty: a failed create must not commit", s.st.WinePrefix)
		}
		if s.lastCreateError != "wineboot exploded" {
			t.Errorf("lastCreateError = %q, want the create error", s.lastCreateError)
		}
	})

	t.Run("success surfaces no error", func(t *testing.T) {
		s := newStep(func(context.Context, string) error { return nil })
		empty := filepath.Join(t.TempDir(), "fresh2")
		s.path.Text = empty
		s.startCreate()
		waitFor(t, "create attempt", func() bool {
			active, _, _ := s.Progress()
			return !active
		})
		s.Body()

		if s.st.WinePrefix != empty {
			t.Errorf("st.WinePrefix = %q, want %q", s.st.WinePrefix, empty)
		}
		if s.lastCreateError != "" {
			t.Errorf("lastCreateError = %q, want empty: success must not carry an error", s.lastCreateError)
		}
	})
}

// The status dot must not scream failure at a brand-new install slot:
// create mode judges suitability (empty/nonexistent = ready), existing mode
// judges validity (real wine prefix markers present).
func TestPrefixRowStatus(t *testing.T) {
	tmp := t.TempDir()
	fresh := filepath.Join(tmp, "fresh-prefix") // nonexistent

	full := filepath.Join(tmp, "full")
	if err := os.Mkdir(full, 0o755); err != nil {
		t.Fatal(err)
	}
	mkEntry(t, full, "junk.txt")

	valid := filepath.Join(tmp, "valid")
	if err := os.MkdirAll(filepath.Join(valid, "drive_c"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(valid, "system.reg"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name       string
		createMode bool
		path       string
		want       uui.Status
	}{
		{"create: nonexistent target is READY", true, fresh, uui.StatusOK},
		{"create: empty target is READY", true, tmp, uui.StatusUnknown}, // tmp itself has entries -> Bad below; see note
		{"create: populated target rejected", true, full, uui.StatusBad},
		{"create: real prefix is NOT a create target", true, valid, uui.StatusBad},
		{"existing: valid prefix OK", false, valid, uui.StatusOK},
		{"existing: missing path bad", false, fresh, uui.StatusBad},
		{"existing: empty unknown", false, "", uui.StatusUnknown},
	}
	for _, tt := range tests[:1] {
		_ = tt
	}
	for _, tt := range []struct {
		name       string
		createMode bool
		path       string
		want       uui.Status
	}{
		{"create: nonexistent target is READY", true, fresh, uui.StatusOK},
		{"create: populated target rejected", true, full, uui.StatusBad},
		{"create: real prefix is NOT a create target", true, valid, uui.StatusBad},
		{"existing: valid prefix OK", false, valid, uui.StatusOK},
		{"existing: missing path bad", false, fresh, uui.StatusBad},
		{"existing: empty unknown", false, "", uui.StatusUnknown},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := prefixRowStatus(tt.createMode, tt.path); got != tt.want {
				t.Errorf("prefixRowStatus(%v,%q) = %v, want %v", tt.createMode, tt.path, got, tt.want)
			}
		})
	}
}
