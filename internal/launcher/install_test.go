package launcher

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestIsValidPrefix(t *testing.T) {
	dir := t.TempDir()
	if IsValidPrefix(dir) {
		t.Fatal("empty prefix reported valid")
	}
	if err := os.MkdirAll(filepath.Join(dir, "drive_c"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "system.reg"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if !IsValidPrefix(dir) {
		t.Fatal("prefix with system.reg + drive_c not detected")
	}
}

func TestIsValidDiabloII(t *testing.T) {
	dir := t.TempDir()
	if IsValidDiabloII(dir) {
		t.Fatal("empty D2 dir reported valid")
	}
	// Classic Diablo II without Lord of Destruction is NOT enough — Median XL
	// requires the expansion (d2exp.mpq).
	if err := os.WriteFile(filepath.Join(dir, "Diablo II.exe"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if IsValidDiabloII(dir) {
		t.Fatal("classic D2 (no LoD) reported valid")
	}
	if err := os.WriteFile(filepath.Join(dir, "d2exp.mpq"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if !IsValidDiabloII(dir) {
		t.Fatal("D2 + LoD not detected")
	}
}

func TestIsValidMedianXL(t *testing.T) {
	dir := t.TempDir()
	if IsValidMedianXL(dir) {
		t.Fatal("empty MXL dir reported valid")
	}
	if err := os.WriteFile(filepath.Join(dir, "Game.exe"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if !IsValidMedianXL(dir) {
		t.Fatal("MXL dir with Game.exe not detected")
	}
}

func TestScanForDiabloII(t *testing.T) {
	prefix := t.TempDir()
	driveC := filepath.Join(prefix, "drive_c")
	d2 := filepath.Join(driveC, "games", "Diablo II")
	if err := os.MkdirAll(d2, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d2, "Diablo II.exe"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d2, "d2exp.mpq"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := scanForDiabloII(prefix)
	if err != nil {
		t.Fatal(err)
	}
	if got != d2 {
		t.Fatalf("got %q want %q", got, d2)
	}
}

func TestFindMedianXL(t *testing.T) {
	d2 := t.TempDir()
	if FindMedianXL(d2) != "" {
		t.Fatal("expected empty when median-xl absent")
	}
	mxl := filepath.Join(d2, "median-xl")
	if err := os.MkdirAll(mxl, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mxl, "Game.exe"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := FindMedianXL(d2); got != mxl {
		t.Fatalf("got %q want %q", got, mxl)
	}
}

func TestParseRegSZ(t *testing.T) {
	const out = "\r\nHKEY_LOCAL_MACHINE\\SOFTWARE\\WOW6432Node\\Blizzard Entertainment\\Diablo II\r\n" +
		"    InstallPath    REG_SZ    C:\\Program Files (x86)\\Diablo II\r\n\r\n"
	got := parseRegSZ(out)
	const want = `C:\Program Files (x86)\Diablo II`
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if parseRegSZ("no value here") != "" {
		t.Fatal("expected empty for missing REG_SZ")
	}
}

// runPrefix must run the named tool with WINEPREFIX, a silenced WINEDEBUG, and
// a blank DISPLAY so probing never pops a window.
func TestRunPrefixCommandSpec(t *testing.T) {
	fr := &fakeRunner{stdout: "ok"}
	out, err := runPrefix(context.Background(), fr, "/prefix", "winepath", "-u", "C:\\D2")
	if err != nil {
		t.Fatalf("runPrefix: %v", err)
	}
	if out != "ok" {
		t.Errorf("stdout = %q, want ok", out)
	}
	spec := fr.lastRun().spec
	if spec.Name != "winepath" {
		t.Errorf("spec.Name = %q, want winepath", spec.Name)
	}
	if spec.Dir != "" {
		t.Errorf("spec.Dir = %q, want empty", spec.Dir)
	}
	wantEnv := map[string]struct{}{
		"WINEPREFIX=/prefix": {}, "WINEDEBUG=-all": {}, "DISPLAY=": {},
	}
	seen := map[string]bool{}
	for _, e := range spec.Env {
		seen[e] = true
	}
	for e := range wantEnv {
		if !seen[e] {
			t.Errorf("spec.Env missing %q; env=%v", e, spec.Env)
		}
	}
	if len(spec.Env) != len(wantEnv) {
		t.Errorf("spec.Env has %d entries, want %d (%v)", len(spec.Env), len(wantEnv), spec.Env)
	}
}

func TestRegQueryParsesInstallPath(t *testing.T) {
	out := "\r\n    InstallPath    REG_SZ    C:\\Program Files (x86)\\Diablo II\r\n"
	fr := &fakeRunner{stdout: out}
	got, err := regQuery(context.Background(), fr, "/p", `HKLM\SOFTWARE\Diablo II`, "InstallPath")
	if err != nil {
		t.Fatalf("regQuery: %v", err)
	}
	if got != `C:\Program Files (x86)\Diablo II` {
		t.Fatalf("regQuery = %q", got)
	}
}

func TestRegQueryMissingValue(t *testing.T) {
	fr := &fakeRunner{stdout: "nothing here"}
	if _, err := regQuery(context.Background(), fr, "/p", "HKLM\\X", "InstallPath"); err == nil {
		t.Fatal("regQuery succeeded for output without a REG_SZ value")
	}
}

// Paths entered by users may use shell shorthand. Everything downstream
// (os.Stat, wine env, registry conversion) needs real absolute paths.
func TestExpandHome(t *testing.T) {
	home, _ := os.UserHomeDir()
	cases := []struct{ in, want string }{
		{"~/.wine", filepath.Join(home, ".wine")},
		{"~/games/d2", filepath.Join(home, "games/d2")},
		{"~", home},
		{"/abs/path", "/abs/path"},
		{"relative/dir", "relative/dir"},
		{"", ""},
		{"~not-home-suffix", "~not-home-suffix"}, // leading ~ then junk stays put unless / follows
	}
	for _, c := range cases {
		if got := ExpandHome(c.in); got != c.want {
			t.Errorf("ExpandHome(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// Configs saved by older versions may contain literal ~ paths; loading must
// heal them so PLAY works without a wizard round-trip.
func TestLoadConfigExpandsTildePaths(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	home, _ := os.UserHomeDir()

	cfgDir := filepath.Join(dir, "mxl-launcher")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	doc := []byte(`{
  "wine_prefix": "~/wine-pfx",
  "diablo_ii_dir": "~/games/D2",
  "median_xl_dir": "~/games/D2/median-xl"
}`)
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), doc, 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadConfig(context.Background())
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	withHome := func(rel string) string { return filepath.Join(home, rel) }
	if cfg.WinePrefix != withHome("wine-pfx") {
		t.Errorf("WinePrefix = %q, want %q", cfg.WinePrefix, withHome("wine-pfx"))
	}
	if cfg.DiabloIIDir != withHome("games/D2") {
		t.Errorf("DiabloIIDir = %q", cfg.DiabloIIDir)
	}
	if cfg.MedianXLDir != withHome("games/D2/median-xl") {
		t.Errorf("MedianXLDir = %q", cfg.MedianXLDir)
	}
}
