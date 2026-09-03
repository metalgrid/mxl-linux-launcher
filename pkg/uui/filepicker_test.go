package uui

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

// launchRecorder is a stand-in for the real SDL launch: it never opens a
// desktop dialog, just records each request in order. Tests drive the SDL
// callback path by calling p.onNative with a chosen filelist/error, exactly
// mirroring what the real (nil-userdata) callback does on the SDL thread.
type launchRecorder struct {
	mu    sync.Mutex
	calls []*pickerRequest
}

func (r *launchRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func (r *launchRecorder) snapshot() []*pickerRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*pickerRequest, len(r.calls))
	copy(out, r.calls)
	return out
}

// newTestPicker returns a picker whose launch is the recorder (no SDL). The
// shared DialogFileCallback is left unset because tests bypass it and call
// onNative directly; NewSDLFilePickerAllocatesOneCallback covers the real
// one-callback allocation.
func newTestPicker(app *App) (*SDLFilePicker, *launchRecorder) {
	p := &SDLFilePicker{app: app}
	rec := &launchRecorder{}
	p.launch = func(req *pickerRequest) {
		rec.mu.Lock()
		rec.calls = append(rec.calls, req)
		rec.mu.Unlock()
	}
	return p, rec
}

// TestSDLFilePickerSatisfiesInterface is the compile assertion.
func TestSDLFilePickerSatisfiesInterface(t *testing.T) {
	var _ FilePicker = (*SDLFilePicker)(nil)
	// Also exercise the real constructor's one-time callback allocation.
	p := NewSDLFilePicker(newTestApp())
	if p.cb == 0 {
		t.Fatal("NewSDLFilePicker did not allocate a DialogFileCallback")
	}
}

// TestSDLFilePickerSerializesFIFO proves only one native dialog is ever active
// and that requests complete in the order they were queued. No desktop/SDL.
func TestSDLFilePickerSerializesFIFO(t *testing.T) {
	app := newTestApp()
	p, rec := newTestPicker(app)

	var mu sync.Mutex
	var got []string
	cb := func(tag string) func(string, error) {
		return func(path string, _ error) {
			mu.Lock()
			got = append(got, tag+":"+path)
			mu.Unlock()
		}
	}

	p.BrowseDirectory(context.Background(), "a", cb("a"))
	p.BrowseDirectory(context.Background(), "b", cb("b"))
	p.BrowseDirectory(context.Background(), "c", cb("c"))
	drainSync(app)

	// Three queued, but only the first launches — the rest wait.
	if rec.count() != 1 {
		t.Fatalf("after 3 enqueues: launched %d, want 1", rec.count())
	}

	// Native completion only queues work; it must not create the next dialog
	// from SDL's callback thread. The main completion delivers a and launches b.
	p.onNative([]string{"/pa"}, "")
	if rec.count() != 1 {
		t.Fatalf("after native a completion: launched %d, want 1", rec.count())
	}
	drainSync(app)
	if rec.count() != 2 {
		t.Fatalf("after main a completion: launched %d, want 2", rec.count())
	}

	p.onNative([]string{"/pb"}, "")
	if rec.count() != 2 {
		t.Fatalf("after native b completion: launched %d, want 2", rec.count())
	}
	drainSync(app)
	if rec.count() != 3 {
		t.Fatalf("after main b completion: launched %d, want 3", rec.count())
	}

	p.onNative([]string{"/pc"}, "")
	drainSync(app)
	if rec.count() != 3 {
		t.Fatalf("after c completion: launched %d, want 3", rec.count())
	}

	mu.Lock()
	defer mu.Unlock()
	want := []string{"a:/pa", "b:/pb", "c:/pc"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

// TestSDLFilePickerDeliversOnMainQueue proves the result is queued, not
// delivered synchronously from the callback, and lands only after drain.
func TestSDLFilePickerDeliversOnMainQueue(t *testing.T) {
	app := newTestApp()
	p, rec := newTestPicker(app)

	var path string
	var err error
	delivered := false
	p.BrowseDirectory(context.Background(), "t", func(pp string, e error) {
		path, err = pp, e
		delivered = true
	})
	drainSync(app)

	if rec.count() != 1 {
		t.Fatalf("launched %d, want 1", rec.count())
	}
	p.onNative([]string{"/pick"}, "")
	if delivered {
		t.Fatal("onDone ran synchronously from the callback; must be queued")
	}

	drainSync(app)
	if !delivered {
		t.Fatal("onDone not delivered after drain")
	}
	if path != "/pick" || err != nil {
		t.Fatalf("got path=%q err=%v, want /pick/<nil>", path, err)
	}
}

// TestSDLFilePickerCancellation proves a cancelled ctx, cancelled after launch,
// makes onDone fire with ctx.Err() and discards the selection.
func TestSDLFilePickerCancellation(t *testing.T) {
	app := newTestApp()
	p, rec := newTestPicker(app)

	ctx, cancel := context.WithCancel(context.Background())
	var path string
	var err error
	p.BrowseDirectory(ctx, "t", func(pp string, e error) { path, err = pp, e })
	drainSync(app)
	if rec.count() != 1 {
		t.Fatalf("launched %d, want 1", rec.count())
	}

	cancel()                             // give up after launch
	p.onNative([]string{"/ignored"}, "") // a real selection arrives
	drainSync(app)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if path != "" {
		t.Fatalf("path = %q, want empty (selection must be ignored)", path)
	}
}

// TestSDLFilePickerCancelVsNativeError distinguishes the two failure shapes:
// a native failure (no cancel) surfaces as a nativeDialogError, while a cancel
// plus a native failure still surfaces ctx.Err().
func TestSDLFilePickerCancelVsNativeError(t *testing.T) {
	app := newTestApp()
	p, _ := newTestPicker(app)

	// Native error, live ctx -> native error, not a cancel.
	var err1 error
	p.BrowseFile(context.Background(), "t", func(_ string, e error) { err1 = e })
	drainSync(app)
	p.onNative(nil, "no portal backend available")
	drainSync(app)
	var nde *nativeDialogError
	if !errors.As(err1, &nde) {
		t.Fatalf("err = %v, want nativeDialogError", err1)
	}
	if errors.Is(err1, context.Canceled) {
		t.Fatal("native error reported as context.Canceled")
	}

	// Cancelled ctx plus a native failure -> cancel wins.
	var err2 error
	ctx, cancel := context.WithCancel(context.Background())
	p.BrowseFile(ctx, "t", func(_ string, e error) { err2 = e })
	drainSync(app)
	cancel()
	p.onNative(nil, "boom")
	drainSync(app)
	if !errors.Is(err2, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled (cancel must win)", err2)
	}
}

// TestSDLFilePickerUserCancel proves an empty list with no SDL error maps to
// ErrDialogCanceled (a no-op for callers), distinct from a native failure.
func TestSDLFilePickerUserCancel(t *testing.T) {
	app := newTestApp()
	p, _ := newTestPicker(app)

	var err error
	p.BrowseFile(context.Background(), "t", func(_ string, e error) { err = e })
	drainSync(app)
	p.onNative(nil, "")
	drainSync(app)
	if !errors.Is(err, ErrDialogCanceled) {
		t.Fatalf("err = %v, want ErrDialogCanceled", err)
	}
}

// TestSDLFilePickerSkipsDeadContext proves a request whose ctx is already done
// when it reaches the front of the queue never opens a native dialog.
func TestSDLFilePickerSkipsDeadContext(t *testing.T) {
	app := newTestApp()
	p, rec := newTestPicker(app)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var err error
	p.BrowseFile(ctx, "t", func(_ string, e error) { err = e })
	drainSync(app) // launches the queued request, which discovers the dead ctx
	drainSync(app) // delivers the logical-cancellation completion

	if rec.count() != 0 {
		t.Fatalf("dead-ctx request launched %d times, want 0", rec.count())
	}
	drainSync(app)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

// TestSDLFilePickerStopDropsResult proves Stop (called at shutdown) makes a
// later callback drop its result instead of posting widget work.
func TestSDLFilePickerStopDropsResult(t *testing.T) {
	app := newTestApp()
	p, _ := newTestPicker(app)

	delivered := false
	p.BrowseDirectory(context.Background(), "t", func(string, error) { delivered = true })
	drainSync(app)

	p.Stop()
	p.onNative([]string{"/x"}, "")
	drainSync(app)
	if delivered {
		t.Fatal("result delivered after Stop")
	}
}

// TestSDLFilePickerConcurrentSerialize enqueues many requests from many
// goroutines and drives each to completion exactly once; under -race it
// verifies the queue serialization is data-race-free and lossless.
func TestSDLFilePickerConcurrentSerialize(t *testing.T) {
	app := newTestApp()
	p, rec := newTestPicker(app)

	const n = 40
	var delivered atomic.Int64
	mkcb := func() func(string, error) {
		return func(string, error) { delivered.Add(1) }
	}

	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.BrowseDirectory(context.Background(), "t", mkcb())
		}()
	}
	wg.Wait()
	drainSync(app)

	// Drive every request to completion once. The next dialog launches only
	// after each native completion is delivered by the main-thread queue.
	for range n {
		p.mu.Lock()
		active := p.active
		p.mu.Unlock()
		if active == nil {
			break
		}
		p.onNative([]string{"/p"}, "")
		drainSync(app)
	}

	if got := delivered.Load(); got != n {
		t.Fatalf("delivered %d, want %d", got, n)
	}
	if got := rec.count(); got != n {
		t.Fatalf("launched %d, want %d", got, n)
	}
}
