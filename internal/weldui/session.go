package weldui

import (
	"context"
	"fmt"
	"log"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
	"github.com/metalgrid/weld"
	"github.com/metalgrid/weld/ui"
	"github.com/metalgrid/weld/ui/widget"
)

// Run owns one launcher window. Read display metrics on the window thread
// before handing the configuration snapshot to the Wine worker.
func Run(ctx context.Context, options weld.Options, display func() launcher.DisplaySource) error {
	cfg, err := launcher.LoadConfig(ctx)
	if err != nil {
		return fmt.Errorf("load launcher settings: %w", err)
	}
	s := &session{ctx: ctx, cfg: cfg, display: display}
	options.OnCloseRequest = s.onClose
	return weld.Run(options, s.build)
}

type session struct {
	ctx         context.Context
	w           *weld.Window
	cfg         *launcher.Config
	home        *home
	root        *widget.OverlayHost
	menu        *widget.OverlayHandle
	beta        *widget.SwitchState
	current     *dialog
	display     func() launcher.DisplaySource
	manifest    *launcher.Manifest
	cancelFetch context.CancelFunc
	launching   bool
}

func (s *session) build(w *weld.Window) (ui.Element, error) {
	s.w = w
	h, err := newHome(s.ctx)
	if err != nil {
		return nil, err
	}
	s.home = h
	h.primaryAction = s.activate
	h.scrollAction = s.openMenu
	if err := s.buildOptions(); err != nil {
		return nil, err
	}
	s.refresh()
	go h.fetch(s.ctx, w)
	return s.root, nil
}

func (s *session) onClose(*weld.CloseRequest) weld.CloseDecision {
	if s.current != nil && s.current.busy {
		return weld.CloseVeto
	}
	return weld.CloseAccept
}

func (s *session) save(cfg launcher.Config) error {
	if err := launcher.SaveConfig(&cfg); err != nil {
		return err
	}
	*s.cfg = cfg
	return nil
}

func (s *session) back() { s.show(nil) }

// SetRoot must run from Post. The home tree stays mounted behind each page.
func (s *session) show(next *dialog) {
	previous := s.current
	err := s.w.Post(func() error {
		if previous != s.current {
			if next != nil {
				next.cancel()
			}
			return nil
		}
		root := s.root
		if next != nil {
			root = widget.NewOverlayHost("launcher", s.home, widget.Overlay{ID: "modal", Content: next, CanDismiss: func() bool {
				// A page may need to cancel a worker before closing. Let its own
				// dismissal callback choose when to replace the tree.
				if next.dismiss != nil {
					next.dismiss()
				}
				return false
			}})
			if _, err := root.Show("modal"); err != nil {
				return err
			}
		}
		if err := s.w.SetRoot(root); err != nil {
			return err
		}
		if previous != nil {
			previous.cancel()
		}
		s.current = next
		if next == nil {
			s.refresh()
		}
		return nil
	})
	if err != nil {
		if next != nil {
			next.cancel()
		}
		log.Printf("switch dialog: %v", err)
	}
}

func (s *session) refresh() {
	if s.cancelFetch != nil {
		s.cancelFetch()
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.cancelFetch = cancel
	s.manifest = nil
	s.syncFooter()
	channel := s.cfg.Channel
	go func() {
		m, err := launcher.FetchManifest(ctx, channel)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("check version: %v", err)
			return
		}
		if err := s.w.Post(func() error {
			if ctx.Err() == nil && s.cfg.Channel == channel {
				s.manifest = m
				s.syncFooter()
			}
			return nil
		}); err != nil && ctx.Err() == nil {
			log.Printf("show version: %v", err)
		}
	}()
}

func (s *session) syncFooter() {
	latest := ""
	if s.manifest != nil {
		latest = s.manifest.Tag
	}
	mode, text := footerState(launcher.IsValidMedianXL(s.cfg.MedianXLDir), s.cfg.MXLVersion, latest)
	if !s.launching {
		s.home.setMode(mode)
	}
	s.home.setVersion(text)
}

func (s *session) activate() {
	if s.launching {
		return
	}
	s.syncFooter()
	switch s.home.mode {
	case setupMode:
		s.setup()
	case updateMode:
		s.update()
	case playMode:
		cfg := *s.cfg
		var display launcher.DisplaySource
		if cfg.VirtualDesktop {
			display = s.display()
		}
		s.launching = true
		s.home.primary.SetText("Starting…")
		go func() {
			launchErr := launcher.LaunchGame(s.ctx, display, &cfg)
			if err := s.w.Post(func() error {
				s.launching = false
				s.syncFooter()
				if launchErr != nil {
					d := s.dialog("Cannot start Median XL")
					details := widget.NewParagraph("launch-error", launchErr.Error(), bodyStyle(16))
					details.SetMaxLines(10)
					d.add(details, 22, 70, 576, 220)
					d.status("Check your Wine prefix and game folder in Setup.")
					d.button("Setup", 350, 410, 116, s.setup)
					d.button("Close", 480, 410, 116, s.back)
					s.show(d)
				}
				return nil
			}); err != nil && s.ctx.Err() == nil {
				log.Printf("finish launch: %v", err)
			}
		}()
	}
}
