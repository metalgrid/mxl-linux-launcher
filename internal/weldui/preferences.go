package weldui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
	"github.com/metalgrid/weld/ui"
	"github.com/metalgrid/weld/ui/widget"
)

func (s *session) preferences() {
	d := s.dialog("Preferences")
	for i, line := range s.cfg.Describe() {
		d.label(line, 22, 60+float32(i)*25, 576)
	}
	var checks []ui.Element
	toggle := func(id ui.ID, label string, y float32, field func(*launcher.Config) *bool) {
		state := widget.NewCheckboxState()
		state.SetChecked(*field(s.cfg))
		check := widget.NewCheckbox(id, label, state, controlStyle(), func(on bool) {
			if d.busy {
				state.SetChecked(*field(s.cfg))
				return
			}
			cfg := *s.cfg
			*field(&cfg) = on
			disableDesktop := s.cfg.VirtualDesktop && !cfg.VirtualDesktop && cfg.WinePrefix != ""
			if err := s.save(cfg); err != nil {
				state.SetChecked(*field(s.cfg))
				d.status("Cannot save settings: " + err.Error())
				return
			}
			d.status("")
			if disableDesktop {
				d.busy = true
				d.dismiss = nil
				d.status("Disabling virtual desktop…")
				go func() {
					err := launcher.SetVirtualDesktop(d.ctx, cfg.WinePrefix, false, 0, 0, 0)
					d.post(func() {
						d.busy = false
						d.dismiss = s.back
						if err != nil {
							d.status("Cannot disable virtual desktop: " + err.Error())
							return
						}
						d.status("Virtual desktop disabled.")
					})
				}()
			}
		})
		checks = append(checks, check)
		d.add(check, 22, y, 390, 34)
	}
	toggle("fullscreen", "Launch in fullscreen", 170, func(c *launcher.Config) *bool { return &c.Fullscreen })
	toggle("wayland", "Native Wayland mode (experimental)", 210, func(c *launcher.Config) *bool { return &c.NativeWayland })
	toggle("virtual-desktop", "Use virtual desktop", 250, func(c *launcher.Config) *bool { return &c.VirtualDesktop })
	if err := styleControls(checks...); err != nil {
		d.status("Cannot load checkbox style: " + err.Error())
	}
	if launcher.IsValidMedianXL(s.cfg.MedianXLDir) {
		installed := launcher.D2GLInstalled(s.cfg.MedianXLDir)
		label := "Install unofficial driver"
		if installed {
			label = "Restore stock driver"
		}
		d.button(label, 22, 304, 250, func() {
			if !d.busy {
				s.confirmDriver(installed, s.cfg.MedianXLDir)
			}
		})
	}
	d.button("Setup", 350, 410, 116, func() {
		if !d.busy {
			s.setup()
		}
	})
	d.button("Close", 480, 410, 116, func() {
		if !d.busy {
			s.back()
		}
	})
	s.show(d)
}

func (s *session) confirmDriver(restore bool, dir string) {
	title, explanation, action := "Install unofficial driver?", "Install the unofficial D2GL graphics driver? Stock files will be backed up.", "Install"
	if restore {
		title, explanation, action = "Restore stock driver?", "Replace the unofficial graphics driver with the backed-up stock files?", "Restore"
	}
	d := s.dialog(title)
	d.label(explanation, 22, 70, 576)
	d.dismiss = s.preferences
	d.button("Cancel", 350, 410, 116, func() {
		if !d.busy {
			s.preferences()
		}
	})
	d.button(action, 480, 410, 116, func() {
		if d.busy {
			return
		}
		d.busy = true
		d.dismiss = nil
		d.status("Working…")
		go func() {
			var err error
			if restore {
				err = restoreDriver(dir)
			} else {
				err = launcher.InstallD2GL(d.ctx, dir, func(frac float32, label string) {
					d.post(func() { d.status(fmt.Sprintf("%s %.0f%%", label, frac*100)) })
				})
			}
			d.post(func() {
				d.busy = false
				d.dismiss = s.preferences
				if err != nil {
					d.status("Driver operation failed: " + err.Error())
					return
				}
				s.preferences()
			})
		}()
	})
	s.show(d)
}

// RestoreD2GL moves stock files one at a time. Keep same-filesystem links to
// both versions until it finishes so a failed restore can be rolled back.
func restoreDriver(dir string) error {
	if !launcher.D2GLInstalled(dir) {
		return fmt.Errorf("d2gl: stock backups are incomplete")
	}
	tmp, err := os.MkdirTemp(dir, ".d2gl-restore-*")
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(tmp)
		}
	}()
	names := []string{"ddraw.dll", "glide3x.dll", "d2gl.mpq"}
	for _, name := range names {
		for _, suffix := range []string{"", ".stock"} {
			path := filepath.Join(dir, name+suffix)
			info, err := os.Lstat(path)
			if err != nil {
				return fmt.Errorf("d2gl backup %s: %w", path, err)
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("d2gl backup %s: not a regular file", path)
			}
			if err := os.Link(path, filepath.Join(tmp, name+suffix)); err != nil {
				return fmt.Errorf("d2gl backup %s: %w", path, err)
			}
		}
	}
	if err := launcher.RestoreD2GL(dir); err != nil {
		errs := []error{err}
		for _, name := range names {
			for _, suffix := range []string{"", ".stock"} {
				if e := os.Rename(filepath.Join(tmp, name+suffix), filepath.Join(dir, name+suffix)); e != nil {
					errs = append(errs, e)
					keep = true
				}
			}
		}
		if keep {
			errs = append(errs, fmt.Errorf("d2gl recovery files retained at %s", tmp))
		}
		return errors.Join(errs...)
	}
	return nil
}
