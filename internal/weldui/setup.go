package weldui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
	"github.com/metalgrid/weld"
	"github.com/metalgrid/weld/ui"
	"github.com/metalgrid/weld/ui/widget"
)

// Setup owns a draft until the install page successfully saves it.
type setupFlow struct {
	*session
	draft      launcher.Config
	win7Prefix string
	installer  string
}

func (s *session) setup() {
	flow := &setupFlow{session: s, draft: *s.cfg}
	if flow.draft.WinePrefix == "" {
		flow.draft.WinePrefix = launcher.ExpandHome("~/.local/share/mxl-launcher/wine")
	}
	flow.wine()
}

// Only the UI thread touches the page or draft. Workers get path snapshots
// and post results through the dialog, which retires them on navigation.
type setupPage struct {
	*dialog
	running bool
}

func (f *setupFlow) page(title string, back func()) *setupPage {
	p := &setupPage{dialog: f.dialog(title)}
	p.dismiss = func() {
		if !p.busy {
			f.back()
		}
	}
	p.button("Cancel", 22, 410, 110, p.dismiss)
	if back != nil {
		p.button("Back", 350, 410, 116, func() {
			if !p.busy {
				back()
			}
		})
	}
	return p
}

func (p *setupPage) run(writing bool, status string, work func(context.Context) (string, error), done func(string, error)) {
	if p.running || p.ctx.Err() != nil {
		return
	}
	p.running, p.busy = true, writing
	p.status(status)
	go func() {
		if p.ctx.Err() != nil {
			return
		}
		result, err := work(p.ctx)
		p.post(func() {
			p.running, p.busy = false, false
			done(result, err)
		})
	}()
}

func (p *setupPage) note(id ui.ID, text string, y, height float32) {
	note := widget.NewParagraph(id, text, bodyStyle(15))
	note.SetMaxLines(int(height / 20))
	p.add(note, 22, y, 576, height)
}

func (p *setupPage) pathInput(id ui.ID, name, value string, y float32, file bool, changed func(string)) *widget.TextState {
	state := widget.NewTextState()
	state.SetText(value)
	input := widget.NewInputBox(id, state, controlStyle(), changed)
	input.SetAccessibleName(name)
	input.SetPlaceholder(name)
	p.add(input, 22, y, 470, 34)
	p.button("Browse…", 502, y, 96, func() {
		if p.running {
			return
		}
		pick := p.w.PickDirectory
		if file {
			pick = p.w.PickFile
		}
		before := state.Text()
		complete := func(path string, err error) {
			if p.ctx.Err() != nil || p.running {
				return
			}
			if err != nil {
				if !errors.Is(err, weld.ErrPickerCancelled) {
					p.status("Cannot open chooser: " + err.Error() + ". Type the path instead.")
				}
				return
			}
			if path != "" && state.Text() == before {
				state.SetText(path)
				changed(path)
			}
		}
		if err := pick(complete); err != nil {
			complete("", err)
		}
	})
	return state
}

func (f *setupFlow) wine() {
	p := f.page("Setup 1 of 5 — Wine", nil)
	p.note("wine-hint", "Median XL is tested on Wine "+launcher.MinWineVersion+" and newer. Install Wine using your distribution’s package manager if it is missing.", 65, 65)
	ready := false
	probe := func() {
		if p.running {
			return
		}
		ready = false
		p.run(false, "Detecting Wine…", func(ctx context.Context) (string, error) {
			raw, parsed, _, err := launcher.WineVersion(ctx)
			return setupWineResult(raw, parsed, err)
		}, func(message string, err error) {
			ready = err == nil
			if err != nil {
				message = err.Error()
			}
			p.status(message)
		})
	}
	p.button("Check again", 22, 145, 130, probe)
	p.button("Next", 480, 410, 116, func() {
		if ready {
			f.prefix()
		}
	})
	f.show(p.dialog)
	probe()
}

func setupWineResult(raw, parsed string, err error) (string, error) {
	if err != nil {
		return "", fmt.Errorf("Wine detection failed: %w", err)
	}
	if raw == "" || parsed == "" {
		return "", errors.New("Wine did not report a version")
	}
	message := "Detected: " + raw
	if !launcher.WineMeetsMinimum(parsed) {
		message += ". Warning: Wine older than " + launcher.MinWineVersion + " may not work."
	}
	return message, nil
}

func (f *setupFlow) prefix() {
	p := f.page("Setup 2 of 5 — Wine prefix", f.wine)
	p.label("Choose a Wine prefix folder", 22, 65, 576)
	validity := p.label("", 22, 140, 576)
	changed := func(path string) {
		f.draft.WinePrefix = path
		resolved, err := setupAbsolutePath(path)
		if err == nil && launcher.IsValidPrefix(resolved) {
			validity.SetText("Existing Wine prefix found.")
		} else {
			validity.SetText("No Wine prefix found at this path.")
		}
	}
	state := p.pathInput("wine-prefix", "Wine prefix folder", f.draft.WinePrefix, 100, false, changed)
	changed(state.Text())
	p.note("prefix-write-notice", "Use an existing Wine prefix, or create one in an empty or new folder. Create prefix runs Wine and writes files at the path above.", 175, 65)
	p.button("Create prefix", 22, 246, 150, func() {
		if p.running {
			return
		}
		path, err := setupAbsolutePath(state.Text())
		if err != nil {
			p.status("Choose a location for the new prefix: " + err.Error())
			return
		}
		p.run(true, "Creating Wine prefix…", func(ctx context.Context) (string, error) {
			if err := checkSetupPrefixTarget(path); err != nil {
				return "", err
			}
			if err := ctx.Err(); err != nil {
				return "", err
			}
			return path, launcher.CreatePrefix(ctx, path)
		}, func(path string, err error) {
			changed(state.Text())
			if err != nil {
				p.status("Cannot create prefix: " + err.Error())
				return
			}
			if f.win7Prefix == path {
				f.win7Prefix = ""
			}
			p.status("Wine prefix created: " + path)
		})
	})
	p.button("Use prefix", 480, 410, 116, func() {
		if p.running {
			return
		}
		path, err := setupAbsolutePath(state.Text())
		if err != nil || !launcher.IsValidPrefix(path) {
			p.status("Choose an existing Wine prefix or create one first.")
			return
		}
		f.draft.WinePrefix = path
		f.windowsVersion()
	})
	f.show(p.dialog)
}

func setupAbsolutePath(value string) (string, error) {
	if value == "" {
		return "", errors.New("no path entered")
	}
	path := launcher.ExpandHome(value)
	if path == value && (value == "~" || strings.HasPrefix(value, "~/")) {
		return "", errors.New("cannot resolve home directory")
	}
	return filepath.Abs(path)
}

// Never initialize Wine in a directory that may contain unrelated files.
func checkSetupPrefixTarget(path string) error {
	if path == "" {
		return errors.New("choose a location for the new prefix")
	}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("inspect prefix location: %w", err)
	case !info.IsDir():
		return errors.New("prefix location must be a directory, not a file or symbolic link")
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return fmt.Errorf("read prefix folder: %w", err)
	}
	if len(entries) != 0 {
		return errors.New("prefix folder is not empty; choose an empty folder")
	}
	return nil
}

func (f *setupFlow) windowsVersion() {
	p := f.page("Setup 3 of 5 — Windows version", f.prefix)
	prefix := f.draft.WinePrefix
	p.note("win7-write-notice", "Median XL requires Windows 7 compatibility. Apply Windows 7 writes to the Wine registry for this prefix:", 65, 55)
	p.note("win7-prefix", prefix, 126, 54)
	if f.win7Prefix == prefix {
		p.status("Windows 7 compatibility applied.")
	}
	p.button("Apply Windows 7", 22, 195, 164, func() {
		if p.running || f.win7Prefix == prefix {
			return
		}
		p.run(true, "Applying Windows 7 compatibility…", func(ctx context.Context) (string, error) {
			if !launcher.IsValidPrefix(prefix) {
				return "", errors.New("Wine prefix is no longer valid")
			}
			return prefix, launcher.SetWindowsVersion(ctx, prefix, "win7")
		}, func(prefix string, err error) {
			if err != nil {
				p.status("Cannot apply Windows 7: " + err.Error())
				return
			}
			f.win7Prefix = prefix
			p.status("Windows 7 compatibility applied.")
		})
	})
	p.button("Next", 480, 410, 116, func() {
		if !p.running && f.win7Prefix == prefix {
			f.diablo()
		} else if !p.running {
			p.status("Apply Windows 7 compatibility before continuing.")
		}
	})
	f.show(p.dialog)
}

func (f *setupFlow) diablo() {
	p := f.page("Setup 4 of 5 — Diablo II", f.windowsVersion)
	prefix := f.draft.WinePrefix
	p.label("Diablo II: Lord of Destruction folder", 22, 60, 576)
	validity := p.label("", 22, 122, 576)
	revision := uint64(0)
	changed := func(path string) {
		revision++
		f.draft.DiabloIIDir = path
		resolved, err := setupAbsolutePath(path)
		if err == nil && launcher.IsValidDiabloII(resolved) {
			validity.SetText("Diablo II and Lord of Destruction found.")
		} else {
			validity.SetText("Not found — the folder needs Diablo II.exe and d2exp.mpq.")
		}
	}
	game := p.pathInput("diablo-folder", "Diablo II folder", f.draft.DiabloIIDir, 84, false, changed)
	changed(game.Text())

	scan := func(previous string, before uint64) {
		p.run(false, "Scanning for Diablo II…", func(ctx context.Context) (string, error) {
			if !launcher.IsValidPrefix(prefix) {
				return "", errors.New("Wine prefix is no longer valid")
			}
			return launcher.FindDiabloII(ctx, prefix)
		}, func(path string, err error) {
			message := "Found Diablo II in the selected Wine prefix."
			switch {
			case err != nil:
				message = "Scan: " + err.Error()
			case before != revision:
				message = "Scan finished; kept the folder you entered."
			default:
				game.SetText(path)
				changed(path)
			}
			p.status(previous + message)
		})
	}
	p.button("Rescan prefix", 22, 156, 142, func() { scan("", revision) })
	p.button("Blizzard download", 176, 156, 166, func() {
		launcher.OpenURL(p.ctx, "https://support.blizzard.com/en/help/article/13867")
	})
	p.note("diablo-installer-notice", "Have the classic game and expansion installer? Run only a trusted .exe. It can write to your selected Wine prefix and other accessible files.", 205, 48)
	installer := p.pathInput("diablo-installer", "Diablo II installer (.exe)", f.installer, 261, true, func(path string) { f.installer = path })
	p.button("Run installer", 22, 303, 142, func() {
		if p.running {
			return
		}
		installerPath, before := installer.Text(), revision
		p.run(true, "Running the installer in the selected Wine prefix…", func(ctx context.Context) (string, error) {
			if !launcher.IsValidPrefix(prefix) {
				return "", errors.New("Wine prefix is no longer valid")
			}
			path, err := setupInstallerPath(installerPath)
			if err != nil {
				return "", err
			}
			return path, launcher.RunInPrefix(ctx, prefix, path)
		}, func(path string, err error) {
			if err != nil && path == "" {
				p.status("Cannot run installer: " + err.Error())
				return
			}
			message := "Installer finished. "
			if err != nil {
				message = "Installer failed: " + err.Error() + ". "
			}
			scan(message, before)
		})
	})
	p.button("Next", 480, 410, 116, func() {
		if p.running {
			return
		}
		path, err := setupAbsolutePath(game.Text())
		if err != nil || !launcher.IsValidDiabloII(path) {
			p.status("Choose the folder for Diablo II with Lord of Destruction installed.")
			return
		}
		f.draft.DiabloIIDir = path
		f.median()
	})
	f.show(p.dialog)
}

func setupInstallerPath(value string) (string, error) {
	path, err := setupAbsolutePath(value)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(filepath.Ext(path), ".exe") {
		return "", errors.New("choose a Windows installer (.exe)")
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("inspect installer: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("the installer must be a regular file")
	}
	return path, nil
}

func (f *setupFlow) installDraft() (launcher.Config, error) {
	cfg := f.draft
	if !launcher.IsValidPrefix(cfg.WinePrefix) || f.win7Prefix != cfg.WinePrefix {
		return launcher.Config{}, errors.New("return to the Wine steps and apply Windows 7 to a valid prefix")
	}
	if !launcher.IsValidDiabloII(cfg.DiabloIIDir) {
		return launcher.Config{}, errors.New("return to the Diablo II step and choose a valid game folder")
	}
	cfg = setupMXLConfig(cfg, *f.cfg)
	if !slices.Contains(launcher.Mirrors, cfg.PreferredMirror) {
		cfg.PreferredMirror = ""
	}
	return cfg, nil
}

func (f *setupFlow) median() {
	p := f.page("Setup 5 of 5 — Median XL", f.diablo)
	p.note("median-write-notice", "Install downloads or updates Median XL and copies Diablo II game data to the folder below. The launcher saves your settings after installation succeeds.", 65, 65)
	destination := setupMXLConfig(f.draft, *f.cfg).MedianXLDir
	p.note("median-folder", destination, 136, 55)
	p.label("Preferred download mirror (other mirrors are fallbacks)", 22, 208, 576)
	group := widget.NewRadioGroupState()
	group.Select("setup-mirror-0")
	for i, mirror := range append([]string{""}, launcher.Mirrors...) {
		label := mirror
		if mirror == "" {
			label = "Auto"
		}
		id := ui.ID(fmt.Sprintf("setup-mirror-%d", i))
		if f.draft.PreferredMirror == mirror {
			group.Select(id)
		}
		radio := widget.NewRadio(id, group, label, controlStyle(), func(ui.ID) { f.draft.PreferredMirror = mirror })
		p.add(radio, 22+144*float32(i%4), 240+36*float32(i/4), 136, 32)
	}
	p.button("Install / Update", 448, 410, 148, func() {
		cfg, err := f.installDraft()
		if err != nil {
			p.status(err.Error())
			return
		}
		if cfg.MedianXLDir != destination {
			p.status("The installation folder changed. Go back and check the Diablo II folder.")
			return
		}
		f.showMXL(cfg, nil, false)
	})
	f.show(p.dialog)
}
