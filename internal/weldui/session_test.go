package weldui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
	"github.com/metalgrid/weld"
	"github.com/metalgrid/weld/ui"
	"github.com/metalgrid/weld/ui/widget"
)

func TestFooterState(t *testing.T) {
	for _, tc := range []struct {
		installed   bool
		tag, latest string
		mode        actionMode
		version     string
	}{
		{false, "", "", setupMode, ""},
		{false, "", "2.1", setupMode, "2.1"},
		{true, "2.1", "", playMode, "2.1"},
		{true, "", "2.1", playMode, "2.1"},
		{true, "2.1", "2.1", playMode, "2.1"},
		{true, "2.1", "BETA-2.2", updateMode, "BETA-2.2 (installed: 2.1)"},
		{true, "BETA-2.2", "2.1", updateMode, "2.1 (installed: BETA-2.2)"},
	} {
		mode, version := footerState(tc.installed, tc.tag, tc.latest)
		if mode != tc.mode || version != tc.version {
			t.Errorf("%+v: got %s, %q", tc, mode, version)
		}
	}
}

func TestSaveOnlyPublishesPersistedConfig(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	s := session{cfg: &launcher.Config{Channel: launcher.ChannelPublic}}
	next := *s.cfg
	next.Channel = launcher.ChannelBeta
	if err := s.save(next); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "mxl-launcher", "config.json")
	if _, err := os.Stat(file); err != nil || *s.cfg != next {
		t.Fatalf("save: %v, config: %+v", err, s.cfg)
	}
	t.Setenv("XDG_CONFIG_HOME", file)
	if err := s.save(launcher.Config{}); err == nil || *s.cfg != next {
		t.Fatalf("failed save changed the session: %v, %+v", err, s.cfg)
	}
}

func TestBetaCaptionAtFractionalWidth(t *testing.T) {
	h, err := newHome(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s := session{ctx: t.Context(), home: h, cfg: &launcher.Config{}}
	if err := s.buildOptions(); err != nil {
		t.Fatal(err)
	}
	ctx := &ui.LayoutContext{Measure: func(text, font string, size float32) (ui.Size, error) {
		if text == "Beta" {
			return ui.Size{Width: 25.2, Height: 18}, nil
		}
		return (*ui.LayoutContext)(nil).MeasureText(text, font, size)
	}}
	size := ui.Size{Width: 900, Height: 600}
	bounds := ui.Constraints{Min: size, Max: size}
	if _, err := s.root.Layout(ctx, bounds); err != nil {
		t.Fatal(err)
	}
	s.openMenu()
	for _, checked := range []bool{false, true} {
		s.beta.SetChecked(checked)
		if _, err := s.root.Layout(ctx, bounds); err != nil {
			t.Fatal(err)
		}
		paint := ui.NewPaintContext(ui.Point{})
		s.root.Paint(paint)
		found := false
		for _, cmd := range paint.Commands() {
			if cmd.Type == ui.PaintText && cmd.Text == "Beta" {
				// The track and gap take 44 pixels to the left of the caption.
				center := cmd.Rect.X + (cmd.Rect.Width-44)/2
				want := scrollBox.X + 72
				if center < want-1 || center > want+1 {
					t.Errorf("Beta group center = %v, want %v", center, want)
				}
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing Beta caption (checked=%t)", checked)
		}
	}
}

func TestOptionsAndModal(t *testing.T) {
	h, err := newHome(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s := session{ctx: t.Context(), home: h, cfg: &launcher.Config{Channel: launcher.ChannelBeta}}
	if err := s.buildOptions(); err != nil {
		t.Fatal(err)
	}
	size := ui.Size{Width: 900, Height: 600}
	paint := func(e ui.Element) {
		t.Helper()
		if _, err := e.Layout(nil, ui.Constraints{Min: size, Max: size}); err != nil {
			t.Fatal(err)
		}
		e.Paint(ui.NewPaintContext(ui.Point{}))
	}
	paint(s.root)
	for _, p := range []struct {
		point ui.Point
		id    ui.ID
	}{{ui.Point{X: 320, Y: 560}, "options"}, {ui.Point{X: 450, Y: 560}, "primary"}} {
		b, _ := h.buttonAt(p.point)
		if b == nil || b.ID() != p.id {
			t.Errorf("no %s button at %+v", p.id, p.point)
		}
	}
	s.openMenu()
	paint(s.root)
	if !s.beta.Checked() {
		t.Fatal("Beta switch did not reflect the saved channel")
	}
	var menuVisible bool
	s.root.InputChildren(func(e ui.Element, visible bool) bool {
		if _, ok := e.(*widget.Popover); ok {
			menuVisible = visible
		}
		return true
	})
	if !menuVisible {
		t.Fatal("missing channel menu")
	}
	// A failed save must restore the switch and leave the channel unchanged.
	badDir := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(badDir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", badDir)
	for _, kind := range []ui.EventType{ui.EventPointerDown, ui.EventPointerUp} {
		s.root.HandleEvent(&ui.EventContext{}, ui.Event{Type: kind, Target: s.root.ID(), Pointer: ui.Point{X: scrollBox.X + 20, Y: scrollBox.Y - 100}})
	}
	paint(s.root)
	version := ui.NewPaintContext(ui.Point{})
	h.version.Paint(version)
	if len(version.Commands()) == 0 || !strings.HasPrefix(version.Commands()[0].Text, "Cannot save channel:") {
		t.Fatal("switch did not report the failed save")
	}
	if !s.beta.Checked() || s.cfg.Channel != launcher.ChannelBeta {
		t.Fatal("failed save changed the beta setting")
	}
	if !s.menu.Close() {
		t.Fatal("Beta switch closed the options panel")
	}
	s.cfg.Channel = launcher.ChannelPublic
	s.openMenu()
	if s.beta.Checked() {
		t.Fatal("Beta switch remained on for stable channel")
	}
	d := s.dialog("Confirm")
	defer d.cancel()
	s.current = d
	clicked := false
	d.button("Save", 480, 410, 110, func() { clicked = true })
	host := widget.NewOverlayHost("launcher", h, widget.Overlay{ID: "modal", Content: d})
	if _, err := host.Show("modal"); err != nil {
		t.Fatal(err)
	}
	paint(host)
	ctx := &ui.EventContext{}
	for _, kind := range []ui.EventType{ui.EventPointerDown, ui.EventPointerUp} {
		host.HandleEvent(ctx, ui.Event{Type: kind, Target: host.ID(), Pointer: ui.Point{X: 655, Y: 499}})
	}
	if !clicked {
		t.Fatal("modal did not route the click to Save")
	}
	d.busy = true
	if s.onClose(nil) != weld.CloseVeto {
		t.Fatal("native close must wait for writes")
	}
	d.busy = false
	if s.onClose(nil) != weld.CloseAccept {
		t.Fatal("idle page blocked close")
	}
}
