package uui

import (
	"sync"
	"testing"
)

// TestNotifyOverwriteCoalescing verifies a burst of Sends collapses to one
// delivery of the latest value — the whole point of Notify vs PostCompletion.
func TestNotifyOverwriteCoalescing(t *testing.T) {
	n := New[int]()
	for v := range 100 {
		n.Send(v)
	}
	if got, ok := n.Drain(); !ok || got != 99 {
		t.Fatalf("drain after burst: got (%d, %v), want (99, true)", got, ok)
	}
	if got, ok := n.Drain(); ok || got != 0 {
		t.Fatalf("drain after coalesced burst already delivered: got (%d, %v), want (0, false)", got, ok)
	}
}

// TestNotifyDrainOnce verifies a pending value is delivered at most once and
// that an empty drain yields the zero value.
func TestNotifyDrainOnce(t *testing.T) {
	n := New[int]()
	if v, ok := n.Drain(); ok || v != 0 {
		t.Fatalf("drain on fresh Notify: got (%d, %v), want (0, false)", v, ok)
	}
	n.Send(42)
	if v, ok := n.Drain(); !ok || v != 42 {
		t.Fatalf("first drain: got (%d, %v), want (42, true)", v, ok)
	}
	if v, ok := n.Drain(); ok || v != 0 {
		t.Fatalf("second drain: got (%d, %v), want (0, false)", v, ok)
	}
}

// TestNotifyPollSafeRepeat verifies the Body() contract: Drain may be called
// repeatedly (three times per frame) and only ever yields a value that was
// Sent since the previous successful drain.
func TestNotifyPollSafeRepeat(t *testing.T) {
	n := New[int]()
	for frame := range 3 {
		// Poll three times per frame, as Body may run: pointer check, event
		// delivery, draw.
		for range 3 {
			if _, ok := n.Drain(); ok {
				t.Fatalf("frame %d: repeated drain delivered a value twice", frame)
			}
		}
		n.Send(frame)
		deliveries, last := 0, 0
		for range 3 {
			v, ok := n.Drain()
			if ok {
				deliveries++
				last = v
			}
		}
		if deliveries != 1 || last != frame {
			t.Fatalf("frame %d: %d deliveries (last %d), want exactly 1 delivery of %d",
				frame, deliveries, last, frame)
		}
	}
}

// TestNotifyRaceHammer hammers the mailbox from many sender goroutines while
// the main-thread stand-in polls (run under -race). Mid-hammer outcomes are
// coalesced and therefore arbitrary; the deterministic check is the sentinel
// the test Sends after all senders finished: the drain loop must observe it,
// and nothing may remain after it.
func TestNotifyRaceHammer(t *testing.T) {
	const (
		senders    = 32
		perSender  = 100
		totalSends = senders * perSender
	)
	sentinel := totalSends + 7 // senders only ever Send [0, totalSends)

	n := New[int]()
	var wg sync.WaitGroup
	for s := range senders {
		wg.Go(func() {
			for i := range perSender {
				n.Send(s*perSender + i)
			}
		})
	}

	// Main-thread stand-in: poll while the senders hammer. Values observed
	// here are arbitrary (latest-wins); each delivery still consumes a Send,
	// so the total can never exceed totalSends.
	delivered := 0
	for range totalSends {
		if _, ok := n.Drain(); ok {
			delivered++
		}
	}
	wg.Wait()
	if delivered > totalSends {
		t.Fatalf("delivered %d values from %d sends", delivered, totalSends)
	}

	// All senders are done, so this Send is now the only pending value: the
	// drain loop must observe it (first iteration, but stay loop-shaped).
	n.Send(sentinel)
	for range 3 {
		if v, ok := n.Drain(); ok {
			if v != sentinel {
				t.Fatalf("drain after Wait observed %d, want sentinel %d", v, sentinel)
			}
			if v, ok := n.Drain(); ok || v != 0 {
				t.Fatalf("drain after sentinel: got (%d, %v), want (0, false)", v, ok)
			}
			return
		}
	}
	t.Fatal("drain loop never observed the sentinel")
}
