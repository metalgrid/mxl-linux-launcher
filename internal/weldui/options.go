package weldui

import (
	"embed"
	"log"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
	"github.com/metalgrid/weld/ui"
	"github.com/metalgrid/weld/ui/widget"
)

//go:embed *.css
var styles embed.FS

func styleControls(elements ...ui.Element) error {
	_, err := widget.LoadThemeFS(styles, "controls.css", "amber.css", "amber.css", elements...)
	return err
}

type betaRow struct {
	*widget.Switch
	inset float32
}

func (r *betaRow) Layout(ctx *ui.LayoutContext, bounds ui.Constraints) (ui.Size, error) {
	// Center the track and caption as one unit. Keep the whole row clickable.
	natural, err := r.Switch.Layout(ctx, ui.Constraints{Max: bounds.Max})
	if err != nil {
		return ui.Size{}, err
	}
	// The full button width also prevents clipping at fractional scales.
	bounds.Min.Width = max(bounds.Min.Width, min(132, bounds.Max.Width))
	size, err := r.Switch.Layout(ctx, bounds)
	if err != nil {
		return ui.Size{}, err
	}
	r.inset = (size.Width - natural.Width) / 2
	return size, nil
}

func (r *betaRow) Paint(ctx *ui.PaintContext) {
	child := ctx.Child(ui.Point{X: r.inset})
	r.Switch.Paint(child)
	ctx.Append(child.Commands())
}

func (s *session) buildOptions() error {
	s.beta = widget.NewSwitchState()
	toggle := widget.NewSwitch("beta", "Beta", s.beta, controlStyle(), func(on bool) {
		cfg := *s.cfg
		cfg.Channel = launcher.ChannelPublic
		if on {
			cfg.Channel = launcher.ChannelBeta
		}
		if err := s.save(cfg); err != nil {
			s.beta.SetChecked(s.cfg.Channel == launcher.ChannelBeta)
			s.home.setVersion("Cannot save channel: " + err.Error())
			return
		}
		s.refresh()
	})
	action := func(id ui.ID, label string, open func()) *widget.Button {
		return widget.NewButton(id, label, controlStyle(), func() {
			if s.menu.Close() {
				open()
			}
		})
	}
	setup := action("open-setup", "Setup", s.setup)
	prefs := action("open-preferences", "Preferences", s.preferences)
	rows := ui.NewColumn("options-rows", &betaRow{Switch: toggle}, setup, prefs)
	panel := widget.NewPopover("options-panel", rows, controlStyle())
	if err := styleControls(panel, toggle, setup, prefs); err != nil {
		return err
	}
	s.root = widget.NewOverlayHost("launcher", s.home, widget.Overlay{ID: "options-popup", Content: panel, InitialFocus: toggle.ID()})
	return nil
}

func (s *session) openMenu() {
	if s.launching {
		return
	}
	s.beta.SetChecked(s.cfg.Channel == launcher.ChannelBeta)
	point := s.home.origin()
	point.X += scrollBox.X
	point.Y += scrollBox.Y - 120
	menu, err := s.root.ShowAt("options-popup", point)
	if err != nil {
		log.Printf("options menu: %v", err)
		return
	}
	s.menu = menu
}
