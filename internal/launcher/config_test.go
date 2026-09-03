package launcher

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// setTestConfigDir points UserConfigDir at a per-test temp directory.
func setTestConfigDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	return filepath.Join(dir, "mxl-launcher")
}

// savedConfig reads back and parses the config from the given config directory.
func savedConfig(t *testing.T, dir string) Config {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("read config.json: %v", err)
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatalf("saved config is not valid JSON: %v\n%s", err, data)
	}
	return c
}

func TestSaveConfigRoundTrip(t *testing.T) {
	want := &Config{
		WinePrefix:      "~/.wine",
		DiabloIIDir:     "/games/d2",
		MedianXLDir:     "/games/d2/median-xl",
		VideoDriver:     "3dfx",
		Fullscreen:      true,
		NativeWayland:   true,
		VirtualDesktop:  true,
		PreferredMirror: "us2",
		Channel:         ChannelBeta,
		MXLVersion:      "BETA-2.14.8",
	}
	dir := setTestConfigDir(t)
	if err := SaveConfig(want); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	got := savedConfig(t, dir)
	switch {
	case got.WinePrefix != want.WinePrefix,
		got.DiabloIIDir != want.DiabloIIDir,
		got.MedianXLDir != want.MedianXLDir,
		got.VideoDriver != want.VideoDriver,
		got.Fullscreen != want.Fullscreen,
		got.NativeWayland != want.NativeWayland,
		got.VirtualDesktop != want.VirtualDesktop,
		got.PreferredMirror != want.PreferredMirror,
		got.Channel != want.Channel,
		got.MXLVersion != want.MXLVersion:
		t.Errorf("round trip mismatch:\n got %+v\nwant %+v", got, want)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".json" && e.Name() != "config.json" {
			t.Errorf("temp file %s left behind in config dir", e.Name())
		}
	}
	info, err := os.Stat(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o644 {
		t.Errorf("config.json mode = %o, want 644", perm)
	}
}

// Saving over an existing config replaces it wholesale: the final state is one
// parseable document, not a mix of old and new bytes.
func TestSaveConfigReplacesExistingCleanly(t *testing.T) {
	dir := setTestConfigDir(t)
	old := &Config{VideoDriver: "other", MXLVersion: "0.9"}
	if err := SaveConfig(old); err != nil {
		t.Fatalf("SaveConfig old: %v", err)
	}
	fresh := &Config{VideoDriver: "3dfx", Channel: ChannelPublic, MXLVersion: "2.13.5"}
	if err := SaveConfig(fresh); err != nil {
		t.Fatalf("SaveConfig fresh: %v", err)
	}
	got := savedConfig(t, dir)
	if got.VideoDriver != "3dfx" || got.MXLVersion != "2.13.5" || got.VideoDriver == "other" {
		t.Errorf("overwritten config = %+v, want the fresh values", got)
	}
}

// A failed save must leave the previously saved config intact.
func TestSaveConfigKeepsOriginalOnFailure(t *testing.T) {
	dir := setTestConfigDir(t)
	first := &Config{MXLVersion: "keep-me"}
	if err := SaveConfig(first); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	// Make the config directory unwritable so the next save cannot place its
	// temp file; requires running unprivileged (the norm for this suite).
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Skipf("cannot harden dir perms in this environment: %v", err)
	}
	defer os.Chmod(dir, 0o700)

	if err := SaveConfig(&Config{MXLVersion: "lost"}); err == nil {
		t.Fatal("SaveConfig succeeded against an unwritable directory")
	}
	got := savedConfig(t, dir)
	if got.MXLVersion != "keep-me" {
		t.Errorf("failed save damaged the stored config: %+v", got)
	}
}
