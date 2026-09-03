package launcher

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
)

// HTTPClient is the subset of *http.Client the launcher needs. Each request
// carries its own context (built with http.NewRequestWithContext), so a
// cancelled context aborts the in-flight Do.
type HTTPClient interface {
	Do(req *http.Request) (*http.Response, error)
}

// CommandSpec describes a process for CommandRunner to execute. Env is appended
// to the parent environment. Stdout/Stderr, when non-nil, are wired to the
// process; a nil Stdout makes Run capture and return the output, and a nil
// Stderr is discarded. Start ignores both.
type CommandSpec struct {
	Name   string
	Args   []string
	Env    []string
	Dir    string
	Stdout io.Writer
	Stderr io.Writer
}

// CommandRunner executes CommandSpecs. Run blocks until the process exits and
// is terminated when ctx is cancelled. Start launches detached from ctx — it
// only refuses if ctx is already cancelled — so fire-and-forget processes (the
// game, xdg-open) outlive the launcher instead of being killed mid-run.
type CommandRunner interface {
	Run(ctx context.Context, spec CommandSpec) (string, error)
	Start(ctx context.Context, spec CommandSpec) error
}

// osRunner is the production CommandRunner backed by os/exec.
type osRunner struct{}

func (osRunner) Run(ctx context.Context, spec CommandSpec) (string, error) {
	cmd := exec.CommandContext(ctx, spec.Name, spec.Args...)
	cmd.Dir = spec.Dir
	cmd.Env = append(os.Environ(), spec.Env...)
	var buf bytes.Buffer
	if spec.Stdout != nil {
		cmd.Stdout = spec.Stdout
	} else {
		cmd.Stdout = &buf
	}
	cmd.Stderr = spec.Stderr
	err := cmd.Run()
	return buf.String(), err
}

func (osRunner) Start(ctx context.Context, spec CommandSpec) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// exec.Command, not CommandContext: a detached process must not be killed
	// when the launcher's context is cancelled.
	cmd := exec.Command(spec.Name, spec.Args...)
	cmd.Dir = spec.Dir
	cmd.Env = append(os.Environ(), spec.Env...)
	cmd.Stdout = spec.Stdout
	cmd.Stderr = spec.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	// Reap the detached child so an exited process does not linger as a
	// zombie while the launcher keeps running. Wait runs detached from ctx
	// by design — the policy above is that these children outlive the
	// launcher — and the exit status is not actionable for the game/browser,
	// so it is deliberately ignored.
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}
