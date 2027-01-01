package weldui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
)

func TestSyncFooter(t *testing.T) {
	dir := t.TempDir()
	h, err := newHome(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s := session{ctx: t.Context(), home: h, cfg: &launcher.Config{MedianXLDir: dir, MXLVersion: "1.0"}}
	check := func(want actionMode) {
		t.Helper()
		s.syncFooter()
		name := h.primary.Accessibility().Name
		if h.mode != want || name != string(want) {
			t.Fatalf("mode %q, accessible name %q; want %q for both", h.mode, name, want)
		}
	}
	check(setupMode)

	if err := os.WriteFile(filepath.Join(dir, "Game.exe"), []byte("test"), 0o600); err != nil {
		t.Fatal(err)
	}
	check(playMode)

	s.manifest = &launcher.Manifest{Tag: "2.0"}
	check(updateMode)
}
