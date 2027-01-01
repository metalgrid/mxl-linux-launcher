package weldui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
)

func TestSetupWineResult(t *testing.T) {
	missing := errors.New("wine not on PATH")
	if _, err := setupWineResult("", "", missing); !errors.Is(err, missing) {
		t.Fatalf("detection failure not preserved: %v", err)
	}
	if _, err := setupWineResult("", "", nil); err == nil {
		t.Fatal("accepted an empty Wine version")
	}
	if text, err := setupWineResult("wine-10.0", "10.0", nil); err != nil || !strings.Contains(text, "Warning") {
		t.Fatalf("older Wine should warn and allow continuing: %q, %v", text, err)
	}
	if text, err := setupWineResult("wine-11.10 (Staging)", "11.10", nil); err != nil || strings.Contains(text, "Warning") || !strings.Contains(text, "(Staging)") {
		t.Fatalf("supported Wine: %q, %v", text, err)
	}
}

func TestSetupPrefixCreationTarget(t *testing.T) {
	empty := t.TempDir()
	nonempty := t.TempDir()
	file := filepath.Join(nonempty, "personal-data")
	writeSetupFixture(t, file)
	link := filepath.Join(nonempty, "dangling-link")
	if err := os.Symlink(filepath.Join(empty, "missing"), link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, path, wantError string }{
		{"missing choice", "", "choose a location"},
		{"new folder", filepath.Join(empty, "new", "wine"), ""},
		{"empty folder", empty, ""},
		{"nonempty folder", nonempty, "not empty"},
		{"regular file", file, "not a file"},
		{"dangling link", link, "symbolic link"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkSetupPrefixTarget(tc.path)
			if tc.wantError == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("expected %q, got %v", tc.wantError, err)
			}
		})
	}
}

func TestSetupInstallerPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	file := filepath.Join(home, "Diablo Setup.EXE")
	writeSetupFixture(t, file)
	if err := os.Mkdir(filepath.Join(home, "directory.exe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if path, err := setupInstallerPath("~/Diablo Setup.EXE"); path != file || err != nil {
		t.Fatalf("typed installer path: got %q, %v", path, err)
	}
	for _, tc := range []struct{ path, wantError string }{
		{"", "no path"},
		{"~/archive.zip", "choose a Windows installer"},
		{"~/not-found.exe", "inspect installer"},
		{"~/directory.exe", "regular file"},
	} {
		if _, err := setupInstallerPath(tc.path); err == nil || !strings.Contains(err.Error(), tc.wantError) {
			t.Errorf("path %q: expected %q, got %v", tc.path, tc.wantError, err)
		}
	}
}

func TestSetupInstallDraft(t *testing.T) {
	prefix, game := t.TempDir(), t.TempDir()
	writeSetupFixture(t, filepath.Join(prefix, "system.reg"))
	if err := os.Mkdir(filepath.Join(prefix, "drive_c"), 0o755); err != nil {
		t.Fatal(err)
	}
	custom := t.TempDir()
	writeSetupFixture(t, filepath.Join(custom, "Game.exe"))
	original := launcher.Config{DiabloIIDir: game, MedianXLDir: custom, MXLVersion: "2.1", Channel: launcher.ChannelBeta, Fullscreen: true}
	persisted := original
	f := &setupFlow{session: &session{cfg: &persisted}, draft: original}
	f.draft.WinePrefix, f.draft.DiabloIIDir = prefix, game
	f.win7Prefix = t.TempDir()
	if _, err := f.installDraft(); err == nil || !strings.Contains(err.Error(), "apply Windows 7") {
		t.Fatalf("Windows 7 applied to another prefix should not allow install: %v", err)
	}
	f.win7Prefix = prefix
	writeSetupFixture(t, filepath.Join(game, "Diablo II.exe"))
	if _, err := f.installDraft(); err == nil || !strings.Contains(err.Error(), "Diablo II step") {
		t.Fatalf("classic-only install should not allow install: %v", err)
	}
	writeSetupFixture(t, filepath.Join(game, "d2exp.mpq"))
	f.draft.PreferredMirror = "auto"
	cfg, err := f.installDraft()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WinePrefix != prefix || cfg.DiabloIIDir != game || cfg.MedianXLDir != original.MedianXLDir || cfg.MXLVersion != original.MXLVersion || cfg.PreferredMirror != "" || cfg.Channel != original.Channel || !cfg.Fullscreen {
		t.Fatalf("unexpected draft: %+v", cfg)
	}

	other := t.TempDir()
	writeSetupFixture(t, filepath.Join(other, "Diablo II.exe"))
	writeSetupFixture(t, filepath.Join(other, "d2exp.mpq"))
	f.draft.DiabloIIDir, f.draft.PreferredMirror = other, "us2"
	cfg, err = f.installDraft()
	if err != nil || cfg.MedianXLDir != filepath.Join(other, "median-xl") || cfg.MXLVersion != "" || cfg.PreferredMirror != "us2" {
		t.Fatalf("changed destination: %+v, %v", cfg, err)
	}
	if persisted != original {
		t.Fatalf("setup changed live config: got %+v, want %+v", persisted, original)
	}
}

func TestSetupPageRefusesWorkAfterDismissal(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	p := &setupPage{dialog: &dialog{ctx: ctx}}
	p.run(true, "writing", nil, nil)
	if p.running || p.busy {
		t.Fatal("a retired page started a write operation")
	}
}

func writeSetupFixture(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}
