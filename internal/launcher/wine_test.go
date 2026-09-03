package launcher

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseWineVersion(t *testing.T) {
	tests := []struct {
		in      string
		parsed  string
		staging bool
	}{
		{"wine-11.12 (Staging)", "11.12", true},
		{"wine-9.0", "9.0", false},
		{"wine-8.0.2 (Staging)", "8.0.2", true},
	}
	for _, tc := range tests {
		parsed, staging := parseWineVersion(tc.in)
		if parsed != tc.parsed || staging != tc.staging {
			t.Errorf("parseWineVersion(%q) = (%q, %v), want (%q, %v)",
				tc.in, parsed, staging, tc.parsed, tc.staging)
		}
	}
}

func TestWineMeetsMinimum(t *testing.T) {
	cases := []struct {
		parsed string
		want   bool
	}{
		{MinWineVersion, true},
		{"11.12", true},
		{"12.0", true},
		{"11.9", false},
		{"9.0", false},
	}
	for _, tc := range cases {
		if got := WineMeetsMinimum(tc.parsed); got != tc.want {
			t.Errorf("WineMeetsMinimum(%q) = %v, want %v", tc.parsed, got, tc.want)
		}
	}
}

func TestWineVersionCommandSpecAndParsing(t *testing.T) {
	fr := &fakeRunner{stdout: "wine-11.12 (Staging)\n"}
	raw, parsed, staging, err := wineVersion(context.Background(), fr)
	if err != nil {
		t.Fatalf("wineVersion: %v", err)
	}
	if raw != "wine-11.12 (Staging)" || parsed != "11.12" || !staging {
		t.Errorf("wineVersion = (%q,%q,%v), want (wine-11.12 (Staging),11.12,true)", raw, parsed, staging)
	}
	spec := fr.lastRun().spec
	if spec.Name != "wine" || len(spec.Args) != 1 || spec.Args[0] != "--version" {
		t.Errorf("spec = %+v, want wine --version", spec)
	}
	wantEnv := map[string]bool{"WINEDEBUG=-all": false, "DISPLAY=": false}
	for _, e := range spec.Env {
		if _, ok := wantEnv[e]; ok {
			wantEnv[e] = true
		}
	}
	for e, found := range wantEnv {
		if !found {
			t.Errorf("spec.Env missing %q; env=%v", e, spec.Env)
		}
	}
	// WineVersion probes must not set WINEPREFIX (uses the user's default).
	for _, e := range spec.Env {
		if len(e) >= len("WINEPREFIX=") && e[:len("WINEPREFIX=")] == "WINEPREFIX=" {
			t.Errorf("wine --version must not pin WINEPREFIX; env=%v", spec.Env)
		}
	}
}

func TestCompareVersion(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"11.10", "11.10", 0},
		{"11.10", "11.12", -1},
		{"11.12", "11.10", 1},
		{"11.9", "11.10", -1}, // different length, numeric not lexical (9 < 10)
		{"11.10", "11.9", 1},
		{"9.0", "10.0", -1},
	}
	for _, tc := range tests {
		got := CompareVersion(tc.a, tc.b)
		if got != tc.want {
			t.Errorf("CompareVersion(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

// A failed wineboot reports WHY: previously the command error was discarded
// and users got only "prefix not created at ...".
func TestCreatePrefixReportsBootFailure(t *testing.T) {
	old := bootPrefixCmd
	bootPrefixCmd = func(ctx context.Context, path string) (string, error) {
		return "wine: '/tmp/x' not accessible\n", errors.New("exit status 1")
	}
	defer func() { bootPrefixCmd = old }()

	err := CreatePrefix(context.Background(), filepath.Join(t.TempDir(), "pfx"))
	if err == nil {
		t.Fatal("CreatePrefix succeeded with a failing wineboot")
	}
	for _, want := range []string{"prefix not created", "exit status 1", "not accessible"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

// Cancellation while booting is reported as cancellation, not a generic
// filesystem failure.
func TestCreatePrefixReportsCancellation(t *testing.T) {
	old := bootPrefixCmd
	bootPrefixCmd = func(ctx context.Context, path string) (string, error) { return "", nil }
	defer func() { bootPrefixCmd = old }()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := CreatePrefix(ctx, filepath.Join(t.TempDir(), "pfx"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

// Success still trusts the filesystem even when wineboot exits non-zero — the
// documented quirk this function exists to tolerate.
func TestCreatePrefixToleratesNonZeroExitOnSuccess(t *testing.T) {
	old := bootPrefixCmd
	bootPrefixCmd = func(ctx context.Context, path string) (string, error) {
		return "", errors.New("exit status 43")
	}
	defer func() { bootPrefixCmd = old }()

	dir := t.TempDir()
	pfx := filepath.Join(dir, "pfx")
	mkFakePrefix(t, pfx)
	if err := CreatePrefix(context.Background(), pfx); err != nil {
		t.Fatalf("valid prefix after non-zero exit: %v", err)
	}
}

// mkFakePrefix lays down the drive_* + system.reg markers IsValidPrefix checks.
func mkFakePrefix(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "drive_c"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "system.reg"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
}
