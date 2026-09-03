package opguard

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// The guard registers one operation: a second begin fails, end clears the slot.
func TestGuardSingleOperation(t *testing.T) {
	var g Guard
	ctx1, ok := g.Begin(context.Background())
	if !ok {
		t.Fatal("first begin rejected")
	}
	if _, ok := g.Begin(context.Background()); ok {
		t.Fatal("second begin accepted while an operation runs")
	}
	g.End()
	ctx2, ok := g.Begin(context.Background())
	if !ok {
		t.Fatal("begin rejected after end released the slot")
	}
	g.End()
	if ctx1 == ctx2 {
		t.Error("distinct operations must get distinct contexts")
	}
}

func TestGuardAbortMarksCause(t *testing.T) {
	var g Guard
	ctx, ok := g.Begin(context.Background())
	if !ok {
		t.Fatal("begin rejected")
	}
	g.Abort() // user dismissed
	// The dismissal keeps the operation registered: only End unregisters.
	if _, ok := g.Begin(context.Background()); ok {
		t.Fatal("abort released the slot; only End unregisters")
	}
	g.End() // completion handler releases registration afterwards

	if err := ctx.Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("ctx.Err = %v, want canceled", err)
	}
	if !AbortedByUser(ctx) {
		t.Error("abortedByUser = false after abort")
	}
	// Abort without any running operation is a no-op (and must not panic).
	g.Abort()
}

// A plain end (operation completed on its own) must NOT look like an abort —
// even though end itself cancels the derived context to release it.
func TestGuardEndWithoutAbortIsNotUserCancelled(t *testing.T) {
	var g Guard
	ctx, ok := g.Begin(context.Background())
	if !ok {
		t.Fatal("begin rejected")
	}
	g.End()
	if AbortedByUser(ctx) {
		t.Error("natural completion misread as user cancellation")
	}
}

// TestGuardEndTwiceAndAbortAfterEnd pins the public-behavior edges of the
// linearized design: a double End must neither panic nor resurrect the slot,
// and an Abort arriving after the operation already completed is a no-op that
// cannot stamp a dismissal cause onto the finished run.
func TestGuardEndTwiceAndAbortAfterEnd(t *testing.T) {
	var g Guard
	opCtx, ok := g.Begin(t.Context())
	if !ok {
		t.Fatal("begin rejected")
	}
	g.End()
	g.End()   // worker-side double release must be harmless
	g.Abort() // nothing active: no panic, no cause
	if AbortedByUser(opCtx) {
		t.Fatal("abort after end misread as user cancellation")
	}
	if _, ok := g.Begin(t.Context()); !ok {
		t.Fatal("double end broke the slot for the next operation")
	}
	g.End()
}

// TestAbortVersusEndLinearized is the deterministic regression for the
// capture-then-invoke design: Abort used to snapshot the cancel function
// under mu and call it after unlocking, so a racing End could cancel(nil)
// first and the context's first-cause-wins rule silently dropped the user's
// ErrCancelled — the completion path then read a dismissed run as natural
// completion. End and Abort now cancel while holding mu, making the claim and
// the cause-recording one atomic step.
//
// Determinism: the invokeCancel seam parks Abort between claiming the
// operation and recording its cause. While it is parked we probe g.mu with
// TryLock — with no other goroutine running there is exactly one possible
// outcome per design: the fixed design holds mu through the claim (probe
// fails), the old one already released it (probe succeeds). No scheduling
// luck is needed to pass; both branches are walked explicitly, so reverting
// the fix fails this test on the deterministic old-design branch.
func TestAbortVersusEndLinearized(t *testing.T) {
	var g Guard
	opCtx, ok := g.Begin(t.Context())
	if !ok {
		t.Fatal("begin rejected")
	}

	claimed := make(chan struct{})
	release := make(chan struct{})
	orig := invokeCancel
	t.Cleanup(func() { invokeCancel = orig })
	invokeCancel = func(cancel context.CancelCauseFunc, cause error) {
		if cause == ErrCancelled { // Abort's call: park mid-claim
			close(claimed)
			<-release
		}
		cancel(cause)
	}

	abortDone := make(chan struct{})
	go func() {
		defer close(abortDone)
		g.Abort()
	}()
	<-claimed // Abort holds the operation but has not recorded its cause yet

	// Probe the lock before starting any End goroutine, so the probe has no
	// contender and its outcome is fixed by the design under test.
	if g.mu.TryLock() {
		g.mu.Unlock()
		// Old design: Abort released mu before cancelling. Start End now and
		// let it run to completion while Abort is parked — its cancel(nil)
		// wins the cause slot.
		endDone := make(chan struct{})
		go func() {
			defer close(endDone)
			g.End()
		}()
		<-endDone
		close(release)
		<-abortDone
		if AbortedByUser(opCtx) {
			t.Fatal("old design unexpectedly preserved the cause; test is broken")
		}
		t.Fatal("End completed while Abort had claimed the operation; user cancellation was lost")
	}

	// Fixed design: Abort is parked holding mu, so a concurrent End cannot
	// record its nil cause. Let Abort finish; End's cancel(nil) becomes a
	// no-op under first-cause-wins.
	endDone := make(chan struct{})
	go func() {
		defer close(endDone)
		g.End()
	}()
	close(release)
	<-abortDone
	<-endDone

	if !AbortedByUser(opCtx) {
		t.Fatal("user abort lost to a racing End")
	}
	g.End() // release the still-registered slot
}

// TestGuardConcurrentAbortAndEnd hammers the two methods against each other
// under the race detector. The outcome is intentionally allowed to be either
// legal linearization — abort-first (ErrCancelled) or end-first (natural
// completion) — but the cause must always be exactly one of those two, never
// missing, and the slot must be free again afterwards. This supplements the
// deterministic TestAbortVersusEndLinearized with scheduler variety.
func TestGuardConcurrentAbortAndEnd(t *testing.T) {
	for range 100 {
		var g Guard
		opCtx, ok := g.Begin(t.Context())
		if !ok {
			t.Fatal("begin rejected")
		}
		var wg sync.WaitGroup
		wg.Go(func() { g.Abort() })
		wg.Go(func() { g.End() })
		wg.Wait()

		cause := context.Cause(opCtx)
		if cause != context.Canceled && cause != ErrCancelled {
			t.Fatalf("cause = %v; exactly one of natural completion or user abort must win", cause)
		}
		if AbortedByUser(opCtx) != (cause == ErrCancelled) {
			t.Fatalf("AbortedByUser disagrees with cause %v", cause)
		}
		if _, ok := g.Begin(t.Context()); !ok {
			t.Fatal("slot not released after concurrent end")
		}
		g.End()
	}
}
