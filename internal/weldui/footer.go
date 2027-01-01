package weldui

import (
	"github.com/metalgrid/mxl-linux-launcher/assets"
	"github.com/metalgrid/weld/ui"
	"github.com/metalgrid/weld/ui/widget"
)

type actionMode string

const (
	setupMode  actionMode = "Setup"
	updateMode actionMode = "Update"
	playMode   actionMode = "Play"
)

const (
	actionY      = 544
	actionHeight = 34
)

var scrollBox = ui.Rect{X: 307, Y: actionY, Width: 34, Height: actionHeight}

type footer struct {
	mode                        actionMode
	primary, scroll             *widget.Button
	primaryAction, scrollAction func()
	icon                        ui.Image
	version                     *widget.Label
}

// A missing channel response must not prevent offline play.
func footerState(installed bool, tag, latest string) (actionMode, string) {
	mode := playMode
	if !installed {
		mode = setupMode
	} else if tag != "" && latest != "" && tag != latest {
		mode = updateMode
	}
	switch {
	case tag == "":
		return mode, latest
	case latest == "" || latest == tag:
		return mode, tag
	default:
		return mode, latest + " (installed: " + tag + ")"
	}
}

func (h *home) addFooter() error {
	icon, err := ui.LoadImageFS(assets.FS(), "ui/scroll-icon.png")
	if err != nil {
		return err
	}
	h.icon = icon
	h.scroll = widget.NewButton("options", "", bodyStyle(14), func() { h.scrollAction() })
	h.scroll.SetAccessibleName("Launcher options")
	h.add(h.scroll, scrollBox.X, scrollBox.Y, scrollBox.Width, scrollBox.Height)
	style := bodyStyle(19)
	style.FontPath = "display"
	style.TextColor = parchment
	h.primary = widget.NewButton("primary", "", style, func() { h.primaryAction() })
	h.setMode(setupMode)
	h.add(h.primary, 353, actionY, 194, actionHeight)
	style.FontSize = 12
	style.TextColor = gold
	h.version = widget.NewLabel("mod-version", "", style)
	h.add(h.version, 150, 580, 600, 20)
	return nil
}

func (f *footer) setMode(mode actionMode) {
	f.mode = mode
	switch mode {
	case setupMode:
		f.primary.SetText("S E T U P")
	case playMode:
		f.primary.SetText("P L A Y")
	case updateMode:
		f.primary.SetText("U P D A T E")
	}
	f.primary.SetAccessibleName(string(mode))
}
func (f *footer) setVersion(text string) { f.version.SetText(text) }
