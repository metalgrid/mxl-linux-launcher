package launcher

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"
)

// Network budgets. The process context normally lives as long as the app, so
// HTTP carries its own deadlines instead of relying on shutdown cancellation.
// Vars so tests can shrink them.
var (
	// manifestTimeout bounds the entire manifest fetch (connect + body): the
	// document is one small JSON file.
	manifestTimeout = 30 * time.Second

	// downloadIdleTimeout is the longest silence tolerated while streaming a
	// download body. Every received chunk re-arms it; a dead or throttled
	// connection therefore errors instead of hanging the UI forever.
	downloadIdleTimeout = 30 * time.Second
)

// metaHTTPClient serves short metadata calls (the release manifest).
var metaHTTPClient = &http.Client{Timeout: manifestTimeout}

// bodyHTTPClient serves large downloads. No total timeout — multi-hundred-MB
// payloads are legitimate — so the deadlines live in the transport stages, and
// a silent mid-body stall is cut by armStallWatchdog below.
var bodyHTTPClient = &http.Client{
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       90 * time.Second,
	},
}

// stallWatchdog cancels its derived context when kick() stops being called.
type stallWatchdog struct {
	timer  *time.Timer
	cancel context.CancelCauseFunc
}

// armStallWatchdog returns a copy of ctx that is cancelled with a "stalled"
// cause if kick is not called again within downloadIdleTimeout. Cancelling
// aborts the in-flight response body, which unblocks the pending Read. The
// caller must defer wd.stop().
func armStallWatchdog(ctx context.Context) (context.Context, *stallWatchdog) {
	dctx, cancel := context.WithCancelCause(ctx)
	w := &stallWatchdog{cancel: cancel}
	w.timer = time.AfterFunc(downloadIdleTimeout, func() {
		cancel(fmt.Errorf("download stalled: no data for %s", downloadIdleTimeout))
	})
	return dctx, w
}

// kick re-arms the watchdog after progress (typically each received chunk).
func (w *stallWatchdog) kick() {
	if w != nil && w.timer != nil {
		w.timer.Reset(downloadIdleTimeout)
	}
}

// stop disarms the watchdog and releases the derived context. Calling it on a
// nil watchdog is a no-op, so callers can defer it even when arming failed.
func (w *stallWatchdog) stop() {
	if w == nil {
		return
	}
	if w.timer != nil {
		w.timer.Stop()
	}
	w.cancel(nil)
}
