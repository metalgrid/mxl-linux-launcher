package opguard

import (
	"context"
	"errors"
	"sync"
)

// ErrCancelled is the cause a dismissal attaches when aborting the
// current operation. Completion handlers compare context.Cause(opCtx) against
// it to suppress "context canceled" noise from status lines.
var ErrCancelled = errors.New("operation cancelled")

// Guard registers one cancellable background operation at a time. Each owner
// embeds its own guard instance alongside its progress state.
//
// Begin runs on the UI thread; End/Abort may run from either side.
type Guard struct {
	mu     sync.Mutex
	cancel context.CancelCauseFunc // non-nil while an operation runs
}

// Begin derives a cancellable child of parent. ok is false when an operation
// is already running — callers treat that exactly like their previous
// already-active flags and bail out without spawning.
func (g *Guard) Begin(parent context.Context) (ctx context.Context, ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.cancel != nil {
		return nil, false
	}
	ctx, g.cancel = context.WithCancelCause(parent)
	return ctx, true
}

// End unregisters the finished operation. It cancels the derived context with
// no cause unless something already cancelled it first — so callers can safely
// read context.Cause(ctx) afterwards to learn whether this run was aborted by
// the user (errOperationCancelled). Call once per successful begin; safe on
// double-calls.
//
// The cancel happens while holding mu, atomically with unregistering: End and
// Abort are linearized against each other, so whichever claims the operation
// under the lock also records its cause. Calling a context cancel function
// under mu is safe here — it only touches context-package internals (their own
// mutexes), which never call back into user code, and Begin already locks
// g.mu before the context-internal locks it takes in WithCancelCause.
func (g *Guard) End() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.cancel != nil {
		invokeCancel(g.cancel, nil)
		g.cancel = nil
	}
}

// Abort marks the running operation as dismissed by the user and cancels it.
// Safe repeatedly and with nothing running. The operation stays registered —
// the worker's End releases the slot — and because the cancel runs under mu,
// a racing End can no longer land its nil-cause cancel first and erase the
// user's ErrCancelled (first cancellation wins inside the context).
func (g *Guard) Abort() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.cancel != nil {
		invokeCancel(g.cancel, ErrCancelled)
	}
}

// invokeCancel is the seam the cancel invocation goes through. It exists only
// so white-box tests can pause a guard method between claiming the operation
// and cancelling it — exactly the window the old capture-then-invoke design
// lost ErrCancelled in. Production always runs the direct call.
var invokeCancel = func(cancel context.CancelCauseFunc, cause error) {
	cancel(cause)
}

// AbortedByUser reports whether opCtx's recorded cause is a dismissal.
func AbortedByUser(opCtx context.Context) bool {
	return errors.Is(context.Cause(opCtx), ErrCancelled)
}
