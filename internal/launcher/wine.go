package launcher

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

func WineVersion(ctx context.Context) (raw, parsed string, staging bool, err error) {
	return wineVersion(ctx, osRunner{})
}

// wineVersion takes the runner so the command spec and version parsing are
// testable without wine installed.
func wineVersion(ctx context.Context, runner CommandRunner) (raw, parsed string, staging bool, err error) {
	spec := CommandSpec{
		Name: "wine",
		Args: []string{"--version"},
		Env:  []string{"WINEDEBUG=-all", "DISPLAY="},
	}
	out, err := runner.Run(ctx, spec)
	if err != nil {
		return "", "", false, err
	}
	raw = strings.TrimSpace(strings.SplitN(out, "\n", 2)[0])
	parsed, staging = parseWineVersion(raw)
	return raw, parsed, staging, nil
}

// parseWineVersion extracts the version core and Staging flag from a
// `wine --version` line: "wine-11.12 (Staging)" -> ("11.12", true).
func parseWineVersion(raw string) (parsed string, staging bool) {
	staging = strings.Contains(raw, "Staging")
	s := strings.TrimPrefix(raw, "wine-")
	if i := strings.IndexAny(s, " \t"); i >= 0 {
		s = s[:i]
	}
	return s, staging
}

// CompareVersion compares two dot-separated numeric version strings.
// Returns -1 if a<b, 0 if equal, 1 if a>b. Missing components are treated as 0.
func CompareVersion(a, b string) int {
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	n := len(as)
	if len(bs) > n {
		n = len(bs)
	}
	for i := 0; i < n; i++ {
		var ai, bi int
		if i < len(as) {
			ai, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			bi, _ = strconv.Atoi(bs[i])
		}
		if ai < bi {
			return -1
		}
		if ai > bi {
			return 1
		}
	}
	return 0
}

// MinWineVersion is the oldest wine release Median XL is tested on; the setup
// wizard warns on anything older.
const MinWineVersion = "11.10"

// WineMeetsMinimum reports whether parsed (a wine version core like "11.12")
// is at least MinWineVersion.
func WineMeetsMinimum(parsed string) bool {
	return CompareVersion(parsed, MinWineVersion) >= 0
}

// bootPrefixCmd runs the wineboot invocation; indirection lets tests stub the
// process boundary (the same role as a CommandRunner seam).
var bootPrefixCmd = func(ctx context.Context, path string) (string, error) {
	if _, err := exec.LookPath("wineboot"); err == nil {
		return runPrefix(ctx, osRunner{}, path, "wineboot", "--init")
	}
	return runPrefix(ctx, osRunner{}, path, "wine", "wineboot", "--init")
}

// CreatePrefix initializes a fresh wine prefix at path via `wineboot --init`.
// wineboot is known to return a non-zero exit code even on successful init, so
// we run it and then trust the filesystem: a valid prefix afterwards = success.
// When no valid prefix results, the wineboot error and output tail are part of
// the failure so users can tell a cancelled run from a missing backend.
func CreatePrefix(ctx context.Context, path string) error {
	// wineboot creates the prefix dir, but its parent must exist first (e.g.
	// ~/.local/share/mxl-launcher for a prefix at .../mxl-launcher/wine).
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("prepare prefix parent: %w", err)
	}
	out, bootErr := bootPrefixCmd(ctx, path)
	if ctx.Err() != nil {
		return fmt.Errorf("prefix creation cancelled: %w", ctx.Err())
	}
	if !IsValidPrefix(path) {
		msg := fmt.Sprintf("prefix not created at %s", path)
		if bootErr != nil {
			msg += fmt.Sprintf(": %v", bootErr)
		} else {
			msg += ": wineboot produced no error but the prefix is incomplete"
		}
		if tail := strings.TrimSpace(out); tail != "" {
			// Keep the last lines — wine puts the actionable bit there.
			lines := strings.Split(tail, "\n")
			if len(lines) > 3 {
				lines = lines[len(lines)-3:]
			}
			msg += "; wineboot said: " + strings.Join(lines, " | ")
		}
		return errors.New(msg)
	}
	return nil
}

// SetWindowsVersion writes the prefix's Windows version (e.g. "win7") to the
// wine registry. Required for Median XL: without win7 it black-screens.
func SetWindowsVersion(ctx context.Context, prefix, version string) error {
	_, err := runPrefix(ctx, osRunner{}, prefix, "wine", "reg", "add",
		`HKCU\Software\Wine`, "/v", "Version", "/t", "REG_SZ", "/d", version, "/f")
	return err
}

// SetVirtualDesktop enables (or disables) wine's "virtual desktop" in the
// prefix, sized to w×h, and scales wine's DPI to dpi so the desktop is readable
// on HiDPI. Enabling mirrors what winecfg's "Emulate a virtual desktop" checkbox
// does. Disabling removes the Desktop value and resets DPI to 96; its errors
// are ignored (the value may not exist). All reg calls run headless via runPrefix.
func SetVirtualDesktop(ctx context.Context, prefix string, enable bool, w, h int32, dpi int) error {
	if enable {
		size := fmt.Sprintf("%dx%d", w, h)
		steps := [][]string{
			{"reg", "add", `HKCU\Software\Wine\Explorer\Desktops`, "/v", "Default", "/t", "REG_SZ", "/d", size, "/f"},
			{"reg", "add", `HKCU\Software\Wine\Explorer`, "/v", "Desktop", "/t", "REG_SZ", "/d", "Default", "/f"},
			{"reg", "add", `HKCU\Control Panel\Desktop`, "/v", "LogPixels", "/t", "REG_DWORD", "/d", strconv.Itoa(dpi), "/f"},
		}
		for _, s := range steps {
			if _, err := runPrefix(ctx, osRunner{}, prefix, "wine", s...); err != nil {
				return fmt.Errorf("virtual desktop: %w", err)
			}
		}
		return nil
	}
	// Disable: drop the Desktop value and reset DPI. Ignore "not found" errors.
	_, _ = runPrefix(ctx, osRunner{}, prefix, "wine", "reg", "delete", `HKCU\Software\Wine\Explorer`, "/v", "Desktop", "/f")
	_, _ = runPrefix(ctx, osRunner{}, prefix, "wine", "reg", "add", `HKCU\Control Panel\Desktop`, "/v", "LogPixels", "/t", "REG_DWORD", "/d", "96", "/f")
	return nil
}

// RunInPrefix launches a Windows executable (e.g. the Diablo II installer)
// inside the given wine prefix, with the user's real display so its GUI shows,
// and blocks until it exits. Unlike runPrefix it does NOT blank DISPLAY. Used
// so an installer the user downloads lands inside the configured prefix
// instead of their default one.
func RunInPrefix(ctx context.Context, prefix, exeLinux string) error {
	spec := CommandSpec{
		Name:   "wine",
		Args:   []string{exeLinux},
		Dir:    filepath.Dir(exeLinux),
		Env:    []string{"WINEPREFIX=" + prefix, "WINEDEBUG=-all"},
		Stdout: os.Stdout,
		Stderr: os.Stderr,
	}
	_, err := (osRunner{}).Run(ctx, spec)
	return err
}
