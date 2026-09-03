package uui

import (
	"sync"
	"sync/atomic"
	"testing"
)

// newTestApp returns an App with only the completion-queue fields usable —
// enough to exercise PostCompletion/drain/stop without SDL.
func newTestApp() *App { return &App{} }

// drainSync runs queued completions on the calling (test) goroutine, mirroring
// what Run does each frame on the main thread.
func drainSync(a *App) { a.drainCompletions() }

// TestCompletionQueueFIFO verifies completions run in the order they were
// posted (the dialog/picker contract relies on FIFO delivery).
func TestCompletionQueueFIFO(t *testing.T) {
	a := newTestApp()
	var got []int
	for i := range 5 {
		i := i
		if !a.PostCompletion(func() { got = append(got, i) }) {
			t.Fatalf("PostCompletion %d rejected", i)
		}
	}
	if len(got) != 0 {
		t.Fatalf("completions ran before drain: %v", got)
	}
	drainSync(a)
	want := []int{0, 1, 2, 3, 4}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

// TestCompletionQueueConcurrency hammers the queue from many goroutines and
// asserts every posted completion runs exactly once (run under -race).
func TestCompletionQueueConcurrency(t *testing.T) {
	a := newTestApp()
	const n = 500
	var posted atomic.Int64
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if a.PostCompletion(func() { posted.Add(1) }) {
			}
		}()
	}
	wg.Wait()
	drainSync(a)
	if got := posted.Load(); got != int64(n) {
		t.Fatalf("ran %d completions, want %d", got, n)
	}
	// A second drain must find nothing left.
	drainSync(a)
	if got := posted.Load(); got != int64(n) {
		t.Fatalf("queue grew after drain: %d", got)
	}
}

// TestCompletionQueueStop verifies that once stopped, new posts are rejected
// and pending callbacks are dropped (never run) — the close-time safety net.
func TestCompletionQueueStop(t *testing.T) {
	a := newTestApp()
	var ran atomic.Int64
	a.PostCompletion(func() { ran.Add(1) })

	a.stopCompletions()
	drainSync(a)
	if got := ran.Load(); got != 0 {
		t.Fatalf("pending completion ran after stop: %d", got)
	}
	if a.PostCompletion(func() { ran.Add(1) }) {
		t.Fatal("PostCompletion accepted after stop")
	}
	// Drain after stop must be a no-op even if something slipped in.
	drainSync(a)
	if got := ran.Load(); got != 0 {
		t.Fatalf("completion ran after stop+drain: %d", got)
	}
}
