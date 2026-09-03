package ui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
	"github.com/metalgrid/mxl-linux-launcher/internal/opguard"
	"github.com/metalgrid/mxl-linux-launcher/pkg/uui"
)

// beginAndEnd mirrors the non-cancelled guard lifecycle of a finished run:
// Begin, then End with no dismissal cause, exactly like run() does before
// the completion path inspects the context.
func beginAndEnd(t *testing.T) context.Context {
	t.Helper()
	var g opguard.Guard
	opCtx, ok := g.Begin(t.Context())
	if !ok {
		t.Fatal("Begin rejected a fresh guard")
	}
	g.End()
	return opCtx
}

// beginAbortEnd mirrors a dismissal: the close button Abort()s and run()'s
// End() fires afterwards without overriding the recorded cause.
func beginAbortEnd(t *testing.T) context.Context {
	t.Helper()
	var g opguard.Guard
	opCtx, ok := g.Begin(t.Context())
	if !ok {
		t.Fatal("Begin rejected a fresh guard")
	}
	g.Abort()
	g.End()
	if !opguard.AbortedByUser(opCtx) {
		t.Fatal("Abort did not record a user-dismissal cause")
	}
	return opCtx
}

func TestUpdateStatusText(t *testing.T) {
	cases := []struct {
		name string
		in   updateDialogStatus
		want string
	}{
		{"success with tag", updateDialogStatus{done: true, tag: "2.13.5"}, "Updated to 2.13.5."},
		{"success without tag", updateDialogStatus{done: true}, "Updated."},
		{"failure", updateDialogStatus{errMsg: "boom"}, "Failed: boom"},
		{"working with label", updateDialogStatus{active: true, label: "data.mpq"}, "data.mpq"},
		{"working without label", updateDialogStatus{active: true}, "Working…"},
		// A cancelled run keeps whatever state existed: active was reset by
		// complete(), nothing else landed — neither success nor failure.
		{"cancelled keeps neutral state", updateDialogStatus{}, "Working…"},
		{"cancelled keeps a prior label", updateDialogStatus{label: "data.mpq"}, "data.mpq"},
	}
	for _, tc := range cases {
		if got := updateStatusText(tc.in); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestUpdateDialogComplete drives the completion bookkeeping through real
// opguard semantics: success records done, error records errMsg, and a
// user dismissal records NEITHER — cancellation must never surface as a
// success or failure status.
func TestUpdateDialogComplete(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		d := &mxlUpdateDialog{}
		opCtx := beginAndEnd(t)
		d.mu.Lock()
		d.tag = "2.13.5" // what run() records when the manifest resolves
		d.mu.Unlock()

		d.complete(opCtx, nil)

		d.mu.Lock()
		got := updateDialogStatus{active: d.active, done: d.done, errMsg: d.errMsg, label: d.label, tag: d.tag}
		d.mu.Unlock()
		if got.active || !got.done || got.errMsg != "" || got.label != "" {
			t.Fatalf("post-success state = %+v, want done with clean flags", got)
		}
		if s := d.desiredStatus(); s != "Updated to 2.13.5." {
			t.Fatalf("desiredStatus = %q, want %q", s, "Updated to 2.13.5.")
		}
	})

	t.Run("success without resolved tag", func(t *testing.T) {
		d := &mxlUpdateDialog{}
		d.complete(beginAndEnd(t), nil)
		if s := d.desiredStatus(); s != "Updated." {
			t.Fatalf("desiredStatus = %q, want %q", s, "Updated.")
		}
	})

	t.Run("error", func(t *testing.T) {
		d := &mxlUpdateDialog{}
		d.complete(beginAndEnd(t), errors.New("disk full"))

		d.mu.Lock()
		done, errMsg := d.done, d.errMsg
		d.mu.Unlock()
		if done || errMsg != "disk full" {
			t.Fatalf("post-error state = done=%v errMsg=%q, want done=false errMsg=disk full", done, errMsg)
		}
		if s := d.desiredStatus(); s != "Failed: disk full" {
			t.Fatalf("desiredStatus = %q, want %q", s, "Failed: disk full")
		}
	})

	t.Run("cancelled with error stays neutral", func(t *testing.T) {
		d := &mxlUpdateDialog{}
		d.mu.Lock()
		d.active = true
		d.label = "data.mpq"
		d.mu.Unlock()

		// The context error from Abort is expected noise, not a failure.
		d.complete(beginAbortEnd(t), context.Canceled)

		d.mu.Lock()
		done, errMsg, active := d.done, d.errMsg, d.active
		d.mu.Unlock()
		if done || errMsg != "" || active {
			t.Fatalf("post-cancel state = done=%v errMsg=%q active=%v, want all neutralized", done, errMsg, active)
		}
		if s := d.desiredStatus(); s == "Updated." || strings.HasPrefix(s, "Failed:") {
			t.Fatalf("cancelled run surfaced as %q; must be neither success nor failure", s)
		}
	})

	t.Run("cancelled with nil error stays neutral", func(t *testing.T) {
		d := &mxlUpdateDialog{}
		d.complete(beginAbortEnd(t), nil)
		if s := d.desiredStatus(); s != "Working…" {
			t.Fatalf("desiredStatus = %q, want %q", s, "Working…")
		}
	})
}

// TestUpdateDialogStatusNotTorn is the torn-snapshot regression. desiredStatus
// used to read active under the mutex but done/errMsg/label after releasing
// it, so a completion landing between the two reads could show "Working…"
// for a run that had just failed. Now one locked snapshot feeds the pure
// decision: the race detector sees no unlocked reads (writer mutates all
// status fields under the mutex), and every observed line is a state the
// dialog can coherently be in.
func TestUpdateDialogStatusNotTorn(t *testing.T) {
	d := &mxlUpdateDialog{}
	var g opguard.Guard
	var stop atomic.Bool

	done := make(chan struct{})
	go func() {
		defer close(done)
		for !stop.Load() {
			// run()-shaped working state: active + label + resolved tag.
			d.mu.Lock()
			d.active = true
			d.label = "data.mpq"
			d.tag = "9.9.9"
			d.mu.Unlock()
			opCtx, ok := g.Begin(t.Context())
			if !ok {
				continue
			}
			g.End()
			// Alternate error/success completions so done, errMsg, label,
			// and tag all keep changing under the lock.
			d.complete(opCtx, errors.New("boom"))
			opCtx, ok = g.Begin(t.Context())
			if !ok {
				continue
			}
			g.End()
			d.complete(opCtx, nil)
		}
	}()

	coherent := map[string]bool{
		"Working…":          true,
		"data.mpq":          true,
		"Failed: boom":      true,
		"Updated to 9.9.9.": true,
	}
	for i := range 100000 {
		if s := d.desiredStatus(); !coherent[s] {
			stop.Store(true)
			<-done
			t.Fatalf("iteration %d: torn status %q; every read must see one coherent state", i, s)
		}
		if i%1024 == 0 {
			runtime.Gosched()
		}
	}
	stop.Store(true)
	<-done

	// Synchronized epilogue: once a failure completion has landed, the very
	// next status read must see it — a stale active flag can no longer mask
	// the failure behind "Working…".
	opCtx, ok := g.Begin(t.Context())
	if !ok {
		t.Fatal("Begin rejected a fresh guard")
	}
	g.End()
	d.complete(opCtx, errors.New("boom"))
	if s := d.desiredStatus(); s != "Failed: boom" {
		t.Fatalf("desiredStatus after failure = %q, want %q", s, "Failed: boom")
	}
}

// TestUpdateDialogAbortWinningCompletionSchedulesNothing pins the dialog
// side of the opguard Abort/End linearization fix: when the user's close
// claims the still-active operation and the worker's run finishes
// successfully anyway, the completion tail must not schedule the success
// actions — no config save, no onDone refresh, no version advance.
//
// d.app is deliberately nil: scheduleSuccess dereferences it, so a regression
// that schedules success for a dismissed run panics loudly here instead of
// silently queueing config/save/onDone for the next frame. The sibling
// natural-completion test uses the same canary inverted to prove this one is
// not vacuous.
func TestUpdateDialogAbortWinningCompletionSchedulesNothing(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := &launcher.Config{MXLVersion: "old"}
	refreshed := false
	d := &mxlUpdateDialog{cfg: cfg, onDone: func() { refreshed = true }}

	opCtx, ok := d.ops.Begin(context.Background())
	if !ok {
		t.Fatal("Begin rejected a fresh guard")
	}
	// The user closes the dialog while the worker is still finishing: the
	// abort claims the live operation (this is the ordering the opguard fix
	// guarantees survives a racing End) ...
	d.ops.Abort()
	// ... and the run completes successfully regardless.
	if err := d.completeRun(opCtx, "2.13.5", nil); err != nil {
		t.Fatalf("completeRun = %v, want nil", err)
	}

	if refreshed {
		t.Fatal("onDone ran for an aborted run")
	}
	if cfg.MXLVersion != "old" {
		t.Fatalf("config mutated for an aborted run: MXLVersion = %q", cfg.MXLVersion)
	}
	if !opguard.AbortedByUser(opCtx) {
		t.Fatal("completion tail erased the user's dismissal cause")
	}
}

// TestUpdateDialogNaturalCompletionReachesScheduler is the anti-vacuity
// control for the abort test above: without a dismissal, completeRun must
// reach scheduleSuccess. The nil-app canary inverts — reaching the scheduler
// dereferences d.app and panics, which this test expects and recovers.
func TestUpdateDialogNaturalCompletionReachesScheduler(t *testing.T) {
	d := &mxlUpdateDialog{cfg: &launcher.Config{}, onDone: func() {}}

	opCtx, ok := d.ops.Begin(context.Background())
	if !ok {
		t.Fatal("Begin rejected a fresh guard")
	}
	reached := func() (panicked bool) {
		defer func() { panicked = recover() != nil }()
		d.completeRun(opCtx, "2.13.5", nil)
		return false
	}()
	if !reached {
		t.Fatal("completeRun skipped scheduleSuccess for a natural completion")
	}
}

// TestApplySuccessOrderAndEffects pins the posted closure's contract: record
// the tag in config, persist it, then refresh the widgets — in that order.
// onDone observes both the in-memory config and the file on disk, so the
// assertions prove mutation-before-save and save-before-refresh.
func TestApplySuccessOrderAndEffects(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg) // keep SaveConfig off the real config

	cfg := &launcher.Config{MXLVersion: "old"}
	var order []string
	d := &mxlUpdateDialog{
		cfg: cfg,
		onDone: func() {
			order = append(order, "onDone")
			if cfg.MXLVersion != "2.13.5" {
				t.Errorf("onDone saw MXLVersion %q; config must be mutated before the refresh hook", cfg.MXLVersion)
			}
			var saved launcher.Config
			data, err := os.ReadFile(filepath.Join(xdg, "mxl-launcher", "config.json"))
			if err != nil {
				t.Errorf("onDone could not read saved config: %v", err)
				return
			}
			if err := json.Unmarshal(data, &saved); err != nil {
				t.Errorf("saved config is not valid JSON: %v", err)
				return
			}
			if saved.MXLVersion != "2.13.5" {
				t.Errorf("onDone saw saved MXLVersion %q; save must precede the refresh hook", saved.MXLVersion)
			}
		},
	}

	d.applySuccess("2.13.5")

	if cfg.MXLVersion != "2.13.5" {
		t.Fatalf("MXLVersion = %q, want 2.13.5", cfg.MXLVersion)
	}
	if len(order) != 1 || order[0] != "onDone" {
		t.Fatalf("onDone calls = %v, want exactly one", order)
	}
}

// TestApplySuccessToleratesSaveFailure preserves the old success-path
// behavior: a failed config save is logged, not fatal — the version still
// lands in memory and the refresh hook still runs. XDG_CONFIG_HOME points at
// a regular file so MkdirAll fails.
func TestApplySuccessToleratesSaveFailure(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", blocker)

	cfg := &launcher.Config{MXLVersion: "old"}
	refreshed := false
	d := &mxlUpdateDialog{cfg: cfg, onDone: func() { refreshed = true }}

	d.applySuccess("2.13.5")

	if cfg.MXLVersion != "2.13.5" {
		t.Fatalf("MXLVersion = %q, want 2.13.5 even when the save fails", cfg.MXLVersion)
	}
	if !refreshed {
		t.Fatal("onDone must still run when the config save fails")
	}
}

// TestApplySuccessNilOnDone pins the "as applicable" part of the completion
// contract: a nil refresh hook is skipped, not dereferenced.
func TestApplySuccessNilOnDone(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	d := &mxlUpdateDialog{cfg: &launcher.Config{}}
	d.applySuccess("2.13.5") // must not panic
}

// TestScheduleSuccessPostsNotInline proves the worker-side seam: scheduling
// the success actions neither mutates config nor runs the refresh hook on
// the calling goroutine — both happen only when the App drains the posted
// closure on the main thread (the accept/drain/stop mechanics are covered by
// pkg/uui's completion-queue tests).
func TestScheduleSuccessPostsNotInline(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := &launcher.Config{MXLVersion: "old"}
	ran := false
	d := &mxlUpdateDialog{
		app:    &uui.App{}, // zero value: completion queue usable without SDL
		cfg:    cfg,
		onDone: func() { ran = true },
	}

	d.scheduleSuccess("2.13.5")

	if ran {
		t.Fatal("onDone ran during scheduleSuccess; it must only run on the main thread")
	}
	if cfg.MXLVersion != "old" {
		t.Fatalf("config mutated during scheduleSuccess: MXLVersion = %q, want old", cfg.MXLVersion)
	}
}
