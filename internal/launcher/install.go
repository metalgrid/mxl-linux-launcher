package launcher

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DetectPrefixes returns valid-looking wine prefixes, in priority order:
// $WINEPREFIX first, then ~/.wine. Only directories containing system.reg and
// drive_c are returned.
func DetectPrefixes() []string {
	var cands []string
	if p := os.Getenv("WINEPREFIX"); p != "" {
		cands = append(cands, p)
	}
	if home, err := os.UserHomeDir(); err == nil {
		cands = append(cands, filepath.Join(home, ".wine"))
	}
	var valid []string
	for _, c := range cands {
		if IsValidPrefix(c) {
			valid = append(valid, c)
		}
	}
	return valid
}

// IsValidPrefix reports whether a directory looks like a wine prefix.
func IsValidPrefix(p string) bool {
	if p == "" {
		return false
	}
	if _, err := os.Stat(filepath.Join(p, "system.reg")); err != nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(p, "drive_c")); err != nil {
		return false
	}
	return true
}

// FindDiabloII locates the Diablo II install under a wine prefix. Primary
// source is the Windows registry InstallPath (queried via wine), which is
// authoritative; falls back to a filesystem scan of drive_c.
func FindDiabloII(ctx context.Context, prefix string) (string, error) {
	for _, key := range []string{
		`HKLM\SOFTWARE\WOW6432Node\Blizzard Entertainment\Diablo II`,
		`HKLM\SOFTWARE\Blizzard Entertainment\Diablo II`,
	} {
		win, err := regQuery(ctx, osRunner{}, prefix, key, "InstallPath")
		if err != nil {
			continue
		}
		if linux, err := wineToLinux(ctx, osRunner{}, prefix, win); err == nil && IsValidDiabloII(linux) {
			return linux, nil
		}
	}
	return scanForDiabloII(prefix)
}

// IsValidDiabloII reports whether a directory contains a Diablo II install
// with the Lord of Destruction expansion (Median XL requires LoD; classic-only
// is detected by the absence of d2exp.mpq).
// ExpandHome resolves a leading shell shorthand (~ or ~/) to the user's home
// directory. os.Stat and friends know nothing about ~, so a literal tilde path
// fails every existence check — this must run wherever user-entered paths
// enter program state. Anything without a leading ~/ stays untouched, so
// absolute and relative paths pass through unharmed.
func ExpandHome(p string) string {
	if p == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return p
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func IsValidDiabloII(p string) bool {
	if p == "" {
		return false
	}
	if _, err := os.Stat(filepath.Join(p, "Diablo II.exe")); err != nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(p, "d2exp.mpq")); err != nil {
		return false
	}
	return true
}

// scanForDiabloII checks common install locations then shallow-globs drive_c.
func scanForDiabloII(prefix string) (string, error) {
	driveC := filepath.Join(prefix, "drive_c")
	try := []string{
		filepath.Join(driveC, "Diablo II"),
		filepath.Join(driveC, "Program Files (x86)", "Diablo II"),
		filepath.Join(driveC, "Program Files", "Diablo II"),
	}
	for _, p := range try {
		if IsValidDiabloII(p) {
			return p, nil
		}
	}
	for _, pat := range []string{
		filepath.Join(driveC, "*", "Diablo II"),
		filepath.Join(driveC, "*", "*", "Diablo II"),
	} {
		matches, _ := filepath.Glob(pat)
		for _, m := range matches {
			if IsValidDiabloII(m) {
				return m, nil
			}
		}
	}
	return "", fmt.Errorf("diablo II not found under %s", driveC)
}

// FindMedianXL returns the Median XL mod folder for a Diablo II install, by
// convention <DiabloII>/median-xl. Empty if not present.
func FindMedianXL(d2Dir string) string {
	cand := filepath.Join(d2Dir, "median-xl")
	if IsValidMedianXL(cand) {
		return cand
	}
	return ""
}

// IsValidMedianXL reports whether a directory contains a Median XL install.
func IsValidMedianXL(p string) bool {
	if p == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(p, "Game.exe"))
	return err == nil
}

// regQuery reads a REG_SZ value from the prefix's Windows registry via wine.
func regQuery(ctx context.Context, runner CommandRunner, prefix, key, value string) (string, error) {
	out, err := runPrefix(ctx, runner, prefix, "wine", "reg", "query", key, "/v", value)
	if err != nil {
		return "", err
	}
	v := parseRegSZ(out)
	if v == "" {
		return "", fmt.Errorf("%s not found", value)
	}
	return v, nil
}

// parseRegSZ extracts the first REG_SZ value from `wine reg query` output.
func parseRegSZ(out string) string {
	for _, line := range strings.Split(out, "\n") {
		i := strings.Index(line, "REG_SZ")
		if i < 0 {
			continue
		}
		return strings.TrimSpace(line[i+len("REG_SZ"):])
	}
	return ""
}

// wineToLinux converts a Windows path to a Linux path under the prefix.
func wineToLinux(ctx context.Context, runner CommandRunner, prefix, winPath string) (string, error) {
	out, err := runPrefix(ctx, runner, prefix, "winepath", "-u", winPath)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// linuxToWindows converts a Linux path to the Windows path wine sees in this
// prefix (via winepath -w). Handles paths anywhere on disk: inside the
// prefix's drive_c becomes C:\..., elsewhere becomes Z:\... (the default
// Linux-root mapping). Used for the launch exe so an install that doesn't live
// under the configured prefix still resolves.
func linuxToWindows(ctx context.Context, runner CommandRunner, prefix, linuxPath string) (string, error) {
	out, err := runPrefix(ctx, runner, prefix, "winepath", "-w", linuxPath)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// runPrefix runs a wine tool (wine, winepath) with WINEPREFIX set, output
// captured to stdout, and the display blanked so no window pops while probing.
// Wine may spawn/attach a wineserver, so calls take ~1-3s; callers should cache
// results.
func runPrefix(ctx context.Context, runner CommandRunner, prefix, name string, args ...string) (string, error) {
	spec := CommandSpec{
		Name: name,
		Args: args,
		Env: []string{
			"WINEPREFIX=" + prefix,
			"WINEDEBUG=-all",
			"DISPLAY=",
		},
	}
	return runner.Run(ctx, spec)
}
