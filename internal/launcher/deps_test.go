package launcher

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeRun struct {
	ctx  context.Context
	spec CommandSpec
}

type fakeRunner struct {
	mu     sync.Mutex
	runs   []fakeRun
	starts []fakeRun
	stdout string
	err    error
}

func (f *fakeRunner) Run(ctx context.Context, spec CommandSpec) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs = append(f.runs, fakeRun{ctx, spec})
	return f.stdout, f.err
}

func (f *fakeRunner) Start(ctx context.Context, spec CommandSpec) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts = append(f.starts, fakeRun{ctx, spec})
	return nil
}

func (f *fakeRunner) lastRun() fakeRun {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.runs[len(f.runs)-1]
}

type fakeHTTPClient struct {
	mu   sync.Mutex
	reqs []*http.Request
	resp *http.Response
	err  error
}

func (f *fakeHTTPClient) Do(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, req)
	if f.err != nil {
		return nil, f.err
	}
	return f.resp, nil
}

func (f *fakeHTTPClient) lastReq() *http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reqs[len(f.reqs)-1]
}

func TestOSRunnerRunCapturesStdout(t *testing.T) {
	out, err := (osRunner{}).Run(context.Background(), CommandSpec{Name: "echo", Args: []string{"hi"}})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out != "hi\n" {
		t.Errorf("stdout = %q, want %q", out, "hi\n")
	}
}

func TestOSRunnerRunRespectsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (osRunner{}).Run(ctx, CommandSpec{Name: "echo", Args: []string{"x"}}); err == nil {
		t.Fatal("Run with a cancelled context returned nil error")
	}
}

func TestOSRunnerRunKillsLongProcessOnDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := (osRunner{}).Run(ctx, CommandSpec{Name: "sleep", Args: []string{"5"}}); err == nil {
		t.Fatal("Run returned nil error for a process that should have been cancelled")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Run was not cancelled promptly: slept %v", elapsed)
	}
}

func TestOSRunnerStartRejectsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := (osRunner{}).Start(ctx, CommandSpec{Name: "true"}); err == nil {
		t.Fatal("Start with a cancelled context returned nil error")
	}
}

// A detached process must survive cancellation of the context it was started
// under — this is the user-approved policy for game launch and xdg-open.
func TestOSRunnerStartDoesNotKillOnCancel(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "survived")
	ctx, cancel := context.WithCancel(context.Background())
	spec := CommandSpec{Name: "sh", Args: []string{"-c", "sleep 1; echo ok > " + marker}}
	if err := (osRunner{}).Start(ctx, spec); err != nil {
		t.Fatalf("Start: %v", err)
	}
	cancel()

	// The process sleeps 1s before writing; give it a generous window, then
	// confirm the marker appeared despite the immediate cancellation.
	var data []byte
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if d, err := os.ReadFile(marker); err == nil {
			data = d
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if data == nil {
		t.Fatal("detached process was killed by ctx cancel (marker never appeared)")
	}
	if strings.TrimSpace(string(data)) != "ok" {
		t.Fatalf("marker = %q, want ok", data)
	}
}

// A detached child must be reaped once it exits; otherwise it lingers as a
// zombie while the launcher keeps running. osRunner.Start runs Wait in a
// background goroutine for exactly this reason. This is Linux-only because it
// observes reaping through /proc.
func TestOSRunnerStartReapsDetachedProcess(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("zombie reap check is /proc-based and Linux-only")
	}
	marker := filepath.Join(t.TempDir(), "pid")
	// sh publishes its own PID, then exits immediately — exactly the case that
	// produces a zombie unless something calls Wait.
	spec := CommandSpec{Name: "sh", Args: []string{"-c", "echo $$ > " + marker}}
	if err := (osRunner{}).Start(context.Background(), spec); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Wait for the child to publish its PID.
	var pid string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if d, err := os.ReadFile(marker); err == nil {
			pid = strings.TrimSpace(string(d))
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid == "" {
		t.Fatal("detached process never published its PID")
	}

	// A reaped process has its /proc entry removed; a zombie (no Wait) keeps
	// it. Poll until it disappears — Start reaps via Wait, so this is quick.
	statusPath := filepath.Join("/proc", pid, "status")
	reaped := false
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.ReadFile(statusPath); err != nil {
			reaped = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !reaped {
		t.Fatalf("detached process %s was not reaped (still a zombie)", pid)
	}
}
