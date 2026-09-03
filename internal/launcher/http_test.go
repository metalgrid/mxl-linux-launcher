package launcher

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A silent mid-body connection must abort with a stall error instead of
// hanging until app shutdown.
func TestDownloadOneAbortsStalledStream(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
		w.(http.Flusher).Flush()
		<-release // then go silent forever
	}))
	defer func() { close(release); server.Close() }()

	oldIdle := downloadIdleTimeout
	downloadIdleTimeout = 80 * time.Millisecond
	defer func() { downloadIdleTimeout = oldIdle }()

	const payload = "ok"
	sum := sha1.Sum([]byte(payload))
	dir := t.TempDir()
	target := filepath.Join(dir, "data.mpq")

	type outcome struct{ err error }
	done := make(chan outcome, 1)
	go func() {
		err := downloadOne(context.Background(), server.Client(), server.URL+"/x",
			target, hex.EncodeToString(sum[:]), int64(len(payload)))
		done <- outcome{err}
	}()
	select {
	case got := <-done:
		if got.err == nil || !strings.Contains(got.err.Error(), "stalled") {
			t.Fatalf("downloadOne = %v, want a stalled-connection error", got.err)
		}
		if _, serr := os.Stat(target); !os.IsNotExist(serr) {
			t.Errorf("aborted download left %s behind", target)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("downloadOne hung on a silent stream instead of aborting")
	}
}

// The manifest fetch must carry its own total deadline.
func TestFetchManifestHonoursDeadline(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		_, _ = io.WriteString(w, sampleManifest)
	}))
	defer func() { close(release); server.Close() }()

	_, err := fetchManifestBounded(context.Background(), server.Client(),
		server.URL, 50*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "exceeded") {
		t.Fatalf("fetchManifestBounded = %v, want a deadline-exceeded error", err)
	}
}

// A steady (chunked but responsive) stream is unaffected by the watchdog.
func TestStallWatchdogAllowsActiveStreams(t *testing.T) {
	const payload = "steady-payload"
	sum := sha1.Sum([]byte(payload))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher := w.(http.Flusher)
		for i := 0; i < len(payload); i++ {
			_, _ = io.WriteString(w, string(payload[i]))
			flusher.Flush()
			time.Sleep(5 * time.Millisecond)
		}
	}))
	defer server.Close()

	oldIdle := downloadIdleTimeout
	downloadIdleTimeout = 60 * time.Millisecond
	defer func() { downloadIdleTimeout = oldIdle }()

	dir := t.TempDir()
	target := filepath.Join(dir, "data.mpq")
	if err := downloadOne(context.Background(), server.Client(), server.URL,
		target, hex.EncodeToString(sum[:]), int64(len(payload))); err != nil {
		t.Fatalf("downloadOne errored on an active stream: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != payload {
		t.Fatalf("data.mpq = %q, %v; want %q", got, err, payload)
	}
}
