package weldui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
	"github.com/metalgrid/weld/ui/widget"
)

func TestSetupMXLConfig(t *testing.T) {
	base := t.TempDir()
	custom := t.TempDir()
	writeMXLFixture(t, custom, "Game.exe")
	current := launcher.Config{DiabloIIDir: base, MedianXLDir: custom, MXLVersion: "stable-tag"}
	draft := launcher.Config{DiabloIIDir: base, Channel: launcher.ChannelBeta, PreferredMirror: "us1", MXLVersion: "stale"}
	kept := setupMXLConfig(draft, current)
	if kept.MedianXLDir != custom || kept.MXLVersion != current.MXLVersion || kept.Channel != draft.Channel || kept.PreferredMirror != draft.PreferredMirror {
		t.Fatalf("existing setup = %+v", kept)
	}

	draft.DiabloIIDir = t.TempDir()
	fresh := setupMXLConfig(draft, current)
	if fresh.MedianXLDir != filepath.Join(draft.DiabloIIDir, "median-xl") || fresh.MXLVersion != "" {
		t.Fatalf("new setup = %+v", fresh)
	}
}

func TestMXLRequestRejectsDestinationAliasingBase(t *testing.T) {
	base := t.TempDir()
	writeMXLFixture(t, base, "Diablo II.exe", "d2exp.mpq")
	alias := filepath.Join(base, "median-xl")
	if err := os.Symlink(base, alias); err != nil {
		t.Fatal(err)
	}
	request := mxlRequest{cfg: launcher.Config{DiabloIIDir: base, MedianXLDir: alias}}
	if err := request.validate(); err == nil || !strings.Contains(err.Error(), "separate folder") {
		t.Fatalf("validate = %v, want refusal to write to the base install", err)
	}
}

func TestMXLRequestFreshInstall(t *testing.T) {
	for _, tc := range []struct {
		name       string
		cancel     bool
		missingMPQ bool
	}{
		{name: "copies base data and returns the installed tag"},
		{name: "cancellation after the mod download skips the base copy", cancel: true},
		{name: "a failed base copy does not produce config to save", missingMPQ: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			writeMXLFixture(t, base, "Diablo II.exe", "d2exp.mpq")
			if !tc.missingMPQ {
				writeMXLFixture(t, base, "d2char.mpq", "d2data.mpq", "d2music.mpq", "d2sfx.mpq", "d2speech.mpq", "d2video.mpq", "d2xmusic.mpq", "d2xtalk.mpq", "d2xvideo.mpq")
			}
			cfg := setupMXLConfig(launcher.Config{DiabloIIDir: base, Channel: launcher.ChannelBeta, PreferredMirror: "us2"}, launcher.Config{})
			manifest := &launcher.Manifest{Tag: "new-tag"}
			request := mxlRequest{cfg: cfg, manifest: manifest}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			install := func(_ context.Context, dir string, m *launcher.Manifest, mirror string, progress func(int, int, int64, int64, string)) error {
				if dir != filepath.Join(base, "median-xl") || m != manifest || mirror != cfg.PreferredMirror {
					t.Fatalf("installer received %q, %v, %q", dir, m, mirror)
				}
				if err := os.Mkdir(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				writeMXLFixture(t, dir, "Game.exe")
				progress(1, 2, 0, 0, "Game.exe")
				return nil
			}
			var sawFile bool
			got, err := request.run(ctx, install, func(fraction float32, text string) {
				if strings.Contains(text, "Game.exe") {
					sawFile = fraction == 0.5
					if tc.cancel {
						cancel()
					}
				}
			})
			if !sawFile {
				t.Fatal("did not receive installer progress")
			}
			_, copyErr := os.Stat(filepath.Join(cfg.MedianXLDir, "d2char.mpq"))
			switch {
			case tc.cancel:
				if !errors.Is(err, context.Canceled) || got != (launcher.Config{}) || !os.IsNotExist(copyErr) {
					t.Fatalf("cancelled: config = %+v, error = %v, copied file stat = %v", got, err, copyErr)
				}
			case tc.missingMPQ:
				if err == nil || !strings.Contains(err.Error(), "copy Diablo II game data") || got != (launcher.Config{}) {
					t.Fatalf("failed copy: config = %+v, error = %v", got, err)
				}
			default:
				cfg.MXLVersion = manifest.Tag
				if err != nil || got != cfg || copyErr != nil {
					t.Fatalf("install: config = %+v, error = %v, copied file stat = %v", got, err, copyErr)
				}
			}
		})
	}
}

func TestMXLPageKeepSavesDraftWithoutDownloading(t *testing.T) {
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	base := t.TempDir()
	mod := t.TempDir()
	writeMXLFixture(t, base, "Diablo II.exe", "d2exp.mpq")
	writeMXLFixture(t, mod, "Game.exe")
	old := launcher.Config{MXLVersion: "old"}
	draft := launcher.Config{DiabloIIDir: base, MedianXLDir: mod, Channel: launcher.ChannelBeta, PreferredMirror: "us1"}
	page := newMXLTestPage(t, &old)
	page.request.cfg = draft
	page.keep()
	data, err := os.ReadFile(filepath.Join(configHome, "mxl-launcher", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved launcher.Config
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if saved != draft || old != draft || !page.saved {
		t.Fatalf("saved = %+v, session = %+v", saved, old)
	}
	if _, err := os.Stat(filepath.Join(mod, "d2exp.mpq")); !os.IsNotExist(err) {
		t.Fatalf("Keep existing should not copy game files; stat = %v", err)
	}
}

func TestMXLPageCancellationWinsBeforeSaving(t *testing.T) {
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	current := launcher.Config{MXLVersion: "old"}
	page := newMXLTestPage(t, &current)
	ctx, cancel := context.WithCancel(page.ctx)
	page.stop, page.busy = cancel, true
	page.dismiss()
	if !page.busy {
		t.Fatal("cancel must keep the window busy until the worker returns")
	}
	page.finish(ctx, launcher.Config{MXLVersion: "new"}, nil)
	if page.busy || page.saved || current.MXLVersion != "old" {
		t.Fatalf("cancelled result changed state: busy = %t, saved = %t, config = %+v", page.busy, page.saved, current)
	}
	if _, err := os.Stat(filepath.Join(configHome, "mxl-launcher")); !os.IsNotExist(err) {
		t.Fatalf("cancelled result touched config: %v", err)
	}
}

func TestMXLPageSaveFailureKeepsResultForRetry(t *testing.T) {
	configHome := t.TempDir()
	writeMXLFixture(t, configHome, "not-a-directory")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(configHome, "not-a-directory"))
	current := launcher.Config{MXLVersion: "old"}
	installed := launcher.Config{MXLVersion: "new"}
	page := newMXLTestPage(t, &current)
	ctx, cancel := context.WithCancel(page.ctx)
	page.stop, page.busy = cancel, true
	page.finish(ctx, installed, nil)
	if page.busy || page.saved || current.MXLVersion != "old" || page.pending == nil || *page.pending != installed {
		t.Fatalf("failed save lost the pending result or changed the session: pending = %+v, config = %+v", page.pending, current)
	}

	t.Setenv("XDG_CONFIG_HOME", configHome)
	page.write()
	if !page.saved || page.pending != nil || current != installed {
		t.Fatalf("save retry did not record the result: pending = %+v, config = %+v", page.pending, current)
	}
}

func newMXLTestPage(t *testing.T, cfg *launcher.Config) *mxlPage {
	t.Helper()
	s := &session{ctx: t.Context(), cfg: cfg}
	d := s.dialog("Test Median XL")
	t.Cleanup(d.cancel)
	return &mxlPage{
		dialog: d, session: s, progress: widget.NewProgressState(), action: "Update",
		closeButton: d.button("Cancel", 22, 410, 132, nil),
		writeButton: d.button("Update", 438, 410, 158, nil),
	}
}

func writeMXLFixture(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
