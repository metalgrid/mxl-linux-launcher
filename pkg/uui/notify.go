package uui

import "sync"

// Notify carries the latest value from any goroutine to the main thread.
// Send overwrites (latest-wins), so a burst of Sends costs one delivery, not
// N — unlike App.PostCompletion. Multi-field results should travel as ONE
// struct value so a drain never observes torn state. The zero value is an
// empty, ready-to-use Notify. Drain is safe to call
// repeatedly on the main thread (Body may run 3x per frame) and yields a
// pending value at most once.
type Notify[T any] struct {
	mu  sync.Mutex
	v   T // pending value; meaningful only while has is set
	has bool
}

// New returns a ready-to-use empty Notify.
func New[T any]() *Notify[T] { return new(Notify[T]) }

// Send stores v as the pending value, overwriting any earlier pending one.
// It is safe to call from any goroutine.
func (n *Notify[T]) Send(v T) {
	n.mu.Lock()
	n.v = v
	n.has = true
	n.mu.Unlock()
}

// Drain returns the pending value and clears the mailbox. Repeated drains
// without an intervening Send return the zero value and false. Main thread
// only, by contract — Widget Body drains state there once per frame.
func (n *Notify[T]) Drain() (v T, ok bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.has {
		return v, false
	}
	n.has = false
	return n.v, true
}
