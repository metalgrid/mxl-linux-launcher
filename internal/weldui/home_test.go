package weldui

import (
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
	"github.com/metalgrid/weld/ui"
	"github.com/metalgrid/weld/ui/widget"
)

func TestCardHighlightOnlyAddsOutline(t *testing.T) {
	h, err := newHome(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	h.setNews([]launcher.NewsItem{{Title: "Patch", TopicID: "42"}})
	paint := func(state ui.StateMetadata) []ui.PaintCommand {
		h.news[0].link.SetStateMetadata(state)
		if _, err := h.Layout(nil, ui.Constraints{Max: ui.Size{Width: 900, Height: 600}}); err != nil {
			t.Fatal(err)
		}
		ctx := ui.NewPaintContext(ui.Point{})
		h.Paint(ctx)
		return ctx.Commands()
	}
	idle := paint(ui.StateMetadata{})
	for _, state := range []ui.StateMetadata{{Hover: true}, {Active: true}, {Focus: true}} {
		commands := paint(state)
		withoutOutline := slices.DeleteFunc(commands, func(c ui.PaintCommand) bool { return c.Type == ui.PaintPath })
		if len(commands) != len(idle)+1 || !reflect.DeepEqual(withoutOutline, idle) {
			t.Errorf("state %+v must add only a border", state)
		}
	}
}

func TestPreview(t *testing.T) {
	h, err := newHome(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	children := func() []ui.Element {
		var all []ui.Element
		h.InputChildren(func(e ui.Element, visible bool) bool { all = append(all, e); return true })
		return all
	}
	initial := children()
	if !slices.ContainsFunc(initial, func(e ui.Element) bool { _, ok := e.(*widget.AnimatedImage); return ok && e.ID() == "logo" }) {
		t.Fatal("missing animated logo")
	}
	post := launcher.NewsItem{Title: "Patch", Content: "New release", TopicID: "42"}
	h.setNews([]launcher.NewsItem{post, post, post, post})
	if len(h.cards) != 3 || !slices.Equal(initial, children()) {
		t.Fatal("news must use three retained slots")
	}
	for _, size := range []ui.Size{{Width: 900, Height: 600}, {Width: 1200, Height: 800}} {
		if _, err := h.Layout(nil, ui.Constraints{Max: size}); err != nil {
			t.Fatal(err)
		}
		ctx := ui.NewPaintContext(ui.Point{})
		h.Paint(ctx)
		logo := ui.Rect{X: (size.Width - 388) / 2, Y: (size.Height - 600) / 2, Width: 388, Height: 134}
		if !slices.ContainsFunc(ctx.Commands(), func(c ui.PaintCommand) bool { return c.Type == ui.PaintImage && c.Rect == logo }) {
			t.Errorf("missing logo at %v", logo)
		}
		for i, pair := range h.navText {
			icon, label := pair[0].Rect, pair[1].Rect
			gap := label.X - icon.X - icon.Width
			right := h.children[i].box.Width - label.X - label.Width
			if gap < 8 || math.Abs(float64(right-icon.X)) > 1.01 || icon.X < 0 {
				t.Errorf("%s: left=%g right=%g gap=%g", links[i].label, icon.X, right, gap)
			}
		}
		o := h.origin()
		for _, test := range []struct {
			x, y float32
			id   ui.ID
		}{{60, 150, "Forums"}, {710, 160, "Patreon"}, {70, 375, "news-0-link"}, {65, 205, "news-0-link"}, {450, 280, "news-1-link"}} {
			b, _ := h.buttonAt(ui.Point{X: o.X + test.x, Y: o.Y + test.y})
			if b == nil || b.ID() != test.id {
				t.Errorf("missed %s at %v", test.id, size)
			}
		}
	}
	h.setNews(nil)
	if len(h.cards) != 1 || !slices.Equal(initial, children()) {
		t.Fatal("offline state changed the input tree")
	}
	h.InputChildren(func(e ui.Element, visible bool) bool {
		if visible && e == h.news[0].link {
			t.Error("offline link is active")
		}
		return true
	})
}
