// Package weldui provides the launcher's Weld screens.
package weldui

import (
	"context"
	"fmt"
	"image"
	"log"
	"math"

	"github.com/metalgrid/mxl-linux-launcher/assets"
	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
	"github.com/metalgrid/weld"
	"github.com/metalgrid/weld/ui"
	"github.com/metalgrid/weld/ui/widget"
)

var links = [...]struct {
	label, url, font string
	glyph            rune
}{
	{"Forums", "https://forum.median-xl.com/", "solid", '\uf075'},
	{"Documentation", "https://docs.median-xl.com/", "solid", '\uf02d'},
	{"Discord", "https://discord.gg/medianxl", "brands", '\uf392'},
	{"Reddit", "https://www.reddit.com/r/MedianXL/", "brands", '\uf281'},
	{"Patreon", "https://www.patreon.com/medianxl", "brands", '\uf3d9'},
}

type placement struct {
	element    ui.Element
	box        ui.Rect
	belowTitle bool
}

type newsCard struct {
	title, body *widget.Paragraph
	footer      *widget.Label
	link        *widget.Button
	topic       string
}

type home struct {
	footer
	background ui.Image
	skins      [3]ui.NineSlice
	navText    [len(links)][2]ui.PaintCommand
	size       ui.Size
	children   []placement
	news       [3]newsCard
	newsStart  int
	cards      []ui.Rect
}

func newHome(ctx context.Context) (*home, error) {
	asset, err := ui.LoadAnimationFS(assets.FS(), "logo.gif")
	if err != nil {
		return nil, err
	}
	logo := widget.NewAnimatedImage("logo", asset)
	logo.SetLoop(true)
	bg, err := ui.LoadImageFS(assets.FS(), "background.png")
	if err != nil {
		return nil, err
	}
	sheet, err := ui.LoadImageFS(assets.FS(), "ui/button.webp")
	if err != nil {
		return nil, err
	}
	h := &home{background: bg}
	for i := range h.skins {
		row, err := sheet.Region(image.Rect(0, i*59, 211, (i+1)*59))
		if err != nil {
			return nil, err
		}
		h.skins[i], err = ui.NewNineSlice(row, ui.SliceInsets{Left: 44, Top: 29, Right: 44, Bottom: 29}, 2)
		if err != nil {
			return nil, err
		}
	}
	for i, link := range links {
		b := widget.NewButton(ui.ID(link.label), "", bodyStyle(14), func() { launcher.OpenURL(ctx, link.url) })
		b.SetAccessibleName(link.label)
		h.add(b, 51+162*float32(i), 146, 150, 32)
	}
	h.add(logo, 256, 0, 388, 134)
	if err := h.addFooter(); err != nil {
		return nil, err
	}
	h.newsStart = len(h.children)
	// Weld requires stable child identities even while a card is hidden.
	for i := range h.news {
		card := &h.news[i]
		id := ui.ID(fmt.Sprintf("news-%d", i))
		titleStyle := bodyStyle(15)
		titleStyle.TextColor = gold
		card.title = widget.NewParagraph(id+"-title", "", titleStyle)
		card.title.SetMaxLines(2)
		card.body = widget.NewParagraph(id+"-body", "", bodyStyle(14))
		card.body.SetMaxLines(7)
		meta := bodyStyle(12)
		meta.TextColor = bronze
		card.footer = widget.NewLabel(id+"-footer", "", meta)
		card.link = widget.NewButton(id+"-link", "", bodyStyle(12), func() {
			if card.topic != "" {
				launcher.OpenURL(ctx, launcher.NewsTopicURLFor(card.topic))
			}
		})
	}
	h.setNews([]launcher.NewsItem{{Title: "Loading news…"}})
	return h, nil
}

func bodyStyle(size float32) widget.Style {
	return widget.Style{FontPath: "body", FontSize: size, TextColor: ui.Color{R: 198, G: 180, B: 153, A: 255}}
}

func (h *home) add(e ui.Element, x, y, width, height float32) {
	h.children = append(h.children, placement{element: e, box: ui.Rect{X: x, Y: y, Width: width, Height: height}})
}

func (h *home) fetch(ctx context.Context, w *weld.Window) {
	feed, err := launcher.FetchNews(ctx)
	if ctx.Err() != nil {
		return
	}
	var posts []launcher.NewsItem
	if err != nil {
		log.Printf("news: %v", err)
	} else {
		posts = feed.News
	}
	if err := w.Post(func() error { h.setNews(posts); return nil }); err != nil && ctx.Err() == nil {
		log.Printf("show news: %v", err)
	}
}

func (h *home) setNews(posts []launcher.NewsItem) {
	h.children = h.children[:h.newsStart]
	h.cards = nil
	if len(posts) == 0 {
		posts = []launcher.NewsItem{{Title: "News unavailable", Content: "Visit the forums for the latest announcements."}}
	}
	count := min(len(posts), len(h.news))
	for i, card := range h.news {
		if i >= count {
			h.news[i].topic = ""
			h.add(card.title, 0, 0, 0, 0)
			h.add(card.body, 0, 0, 0, 0)
			h.add(card.footer, 0, 0, 0, 0)
			h.add(card.link, 0, 0, 0, 0)
			continue
		}
		p := posts[i]
		x := 450 - 135*float32(count) + 6 + 270*float32(i)
		h.cards = append(h.cards, ui.Rect{X: x, Y: 190, Width: 258, Height: 214})
		card.title.SetText(p.Title)
		card.body.SetText(p.Content)
		card.footer.SetText(p.Footer())
		h.add(card.title, x+10, 200, 238, 36)
		h.add(card.body, x+10, 200, 238, 165)
		h.children[len(h.children)-1].belowTitle = true
		h.add(card.footer, x+10, 375, 238, 20)
		h.news[i].topic = p.TopicID
		if p.TopicID == "" {
			h.add(card.link, 0, 0, 0, 0)
			continue
		}
		card.link.SetAccessibleName("Read on the forums: " + p.Title)
		h.add(card.link, x, 190, 258, 214)
	}
}

func (*home) ID() ui.ID { return "home" }
func (h *home) InputChildren(yield func(ui.Element, bool) bool) {
	for _, c := range h.children {
		if !yield(c.element, c.box.Width > 0) {
			return
		}
	}
}

// Weld left-aligns mixed icon buttons. Measure both faces to center the pair
// without changing the button's hit area or its accessible name.
func (h *home) layoutNav(ctx *ui.LayoutContext, i int, box ui.Rect) error {
	link := links[i]
	runs := [2]ui.PaintCommand{
		{Type: ui.PaintText, Text: string(link.glyph), FontPath: link.font, FontSize: 18, Color: bronze},
		{Type: ui.PaintText, Text: link.label, FontPath: "body", FontSize: 14, Color: parchment},
	}
	const gap = 9
	width := float32(gap)
	for j := range runs {
		run := &runs[j]
		size, err := ctx.MeasureText(run.Text, run.FontPath, run.FontSize)
		if err != nil {
			return err
		}
		run.Rect = ui.Rect{Width: size.Width, Height: size.Height, Y: float32(math.Round(float64(box.Height-size.Height) / 2))}
		width += size.Width
	}
	runs[0].Rect.X = float32(math.Round(float64(box.Width-width) / 2))
	runs[1].Rect.X = runs[0].Rect.X + runs[0].Rect.Width + gap
	h.navText[i] = runs
	return nil
}

func (h *home) Layout(ctx *ui.LayoutContext, bounds ui.Constraints) (ui.Size, error) {
	h.size = bounds.Max
	var previousBottom float32
	for i := range h.children {
		c := &h.children[i]
		if c.box.Width == 0 {
			continue
		}
		if i < len(links) || c.element == h.primary {
			b := c.element.(*widget.Button)
			state := b.StateMetadata()
			skin := h.skins[0]
			if state.Active {
				skin = h.skins[1]
			} else if state.Hover || state.Focus {
				skin = h.skins[2]
			}
			b.SetSkin(skin)
		}
		if i < len(links) {
			if err := h.layoutNav(ctx, i, c.box); err != nil {
				return ui.Size{}, fmt.Errorf("measure %s: %w", c.element.ID(), err)
			}
		}
		if c.belowTitle {
			bottom := c.box.Y + c.box.Height
			c.box.Y = previousBottom + 6
			c.box.Height = bottom - c.box.Y
		}
		size := ui.Size{Width: c.box.Width, Height: c.box.Height}
		constraints := ui.Constraints{Min: size, Max: size}
		if _, ok := c.element.(*widget.Paragraph); ok {
			constraints.Min.Height = 0
		}
		if c.element == h.version {
			constraints.Min.Width = 0
		}
		measured, err := c.element.Layout(ctx, constraints)
		if err != nil {
			return ui.Size{}, fmt.Errorf("layout %s: %w", c.element.ID(), err)
		}
		if c.element == h.version {
			c.box.X = 450 - float32(math.Round(float64(measured.Width)/2))
		}
		previousBottom = c.box.Y + measured.Height
	}
	return h.size, nil
}

func (h *home) origin() ui.Point {
	return ui.Point{X: (h.size.Width - 900) / 2, Y: (h.size.Height - 600) / 2}
}
func (h *home) Paint(ctx *ui.PaintContext) {
	bounds := ui.Rect{Width: h.size.Width, Height: h.size.Height}
	ctx.SetClip(bounds)
	ctx.DrawImage(h.background, bounds)
	shade := func(r ui.Rect, a uint8) { ctx.Add(ui.PaintCommand{Type: ui.PaintRect, Rect: r, Color: ui.Color{A: a}}) }
	shade(bounds, 76)
	o := h.origin()
	shade(ui.Rect{Width: h.size.Width, Height: o.Y + 38}, 85)
	shade(ui.Rect{Y: o.Y + 472, Width: h.size.Width, Height: o.Y + 128}, 110)
	for i, r := range h.cards {
		r.X += o.X
		r.Y += o.Y
		edge := ui.Color{R: 164, G: 140, B: 108, A: 74}
		state := h.news[i].link.StateMetadata()
		ctx.Add(ui.PaintCommand{Type: ui.PaintRoundedRect, Rect: r, Color: edge, RoundedRect: ui.RoundedRect{Radius: 7}})
		inner := ui.Rect{X: r.X + 1, Y: r.Y + 1, Width: r.Width - 2, Height: r.Height - 2}
		ctx.Add(ui.PaintCommand{Type: ui.PaintRoundedRect, Rect: inner, Color: ui.Color{A: 175}, RoundedRect: ui.RoundedRect{Radius: 6}})
		if h.news[i].topic != "" && (state.Hover || state.Active || state.Focus) {
			highlightCard(ctx, r)
		}
	}
	for i, c := range h.children {
		if c.box.Width == 0 {
			continue
		}
		child := ctx.Child(ui.Point{X: o.X + c.box.X, Y: o.Y + c.box.Y})
		child.SetClip(ui.Rect{Width: c.box.Width, Height: c.box.Height})
		c.element.Paint(child)
		if c.element == h.scroll {
			state := h.scroll.StateMetadata()
			if state.Hover || state.Focus {
				child.Add(ui.PaintCommand{Type: ui.PaintRect, Rect: ui.Rect{Width: 34, Height: 34}, Color: ui.Color{R: 210, G: 145, B: 72, A: 55}})
			}
			_ = child.DrawImage(h.icon, ui.Rect{Width: 34, Height: 34})
		}
		if i < len(links) {
			for _, run := range h.navText[i] {
				child.Add(run)
			}
		}
		ctx.Append(child.Commands())
	}
}

// Stroke inside the outer edge so the translucent card keeps its idle color.
func highlightCard(ctx *ui.PaintContext, r ui.Rect) {
	const radius = 7
	const quarter = math.Pi / 2
	left, right := r.X+radius, r.X+r.Width-radius
	top, bottom := r.Y+radius, r.Y+r.Height-radius
	var path ui.Path
	path.Arc(ui.Point{X: right, Y: top}, radius-0.5, -quarter, quarter)
	path.Arc(ui.Point{X: right, Y: bottom}, radius-0.5, 0, quarter)
	path.Arc(ui.Point{X: left, Y: bottom}, radius-0.5, quarter, quarter)
	path.Arc(ui.Point{X: left, Y: top}, radius-0.5, math.Pi, quarter)
	path.Close()
	_ = ctx.DrawPath(&path, ui.Stroke{Width: 1, Color: ui.Color{R: 210, G: 145, B: 72, A: 200}})
}

func (h *home) buttonAt(p ui.Point) (*widget.Button, ui.Point) {
	o := h.origin()
	p.X -= o.X
	p.Y -= o.Y
	for _, c := range h.children {
		if b, ok := c.element.(*widget.Button); ok && c.box.Width > 0 && c.box.Contains(p) {
			return b, ui.Point{X: p.X - c.box.X, Y: p.Y - c.box.Y}
		}
	}
	return nil, ui.Point{}
}
func (h *home) CursorAt(p ui.Point) ui.Cursor {
	if b, _ := h.buttonAt(p); b != nil {
		return ui.CursorPointer
	}
	return ui.CursorDefault
}
func (h *home) HandleEvent(ctx *ui.EventContext, e ui.Event) bool {
	switch e.Type {
	case ui.EventPointerMove, ui.EventPointerDown, ui.EventPointerUp:
		b, p := h.buttonAt(e.Pointer)
		if b == nil {
			return false
		}
		e.Target = b.ID()
		e.Pointer = p
		return ctx.HandleEvent(b, e)
	}
	for _, c := range h.children {
		if c.box.Width > 0 && c.element.ID() == e.Target {
			return ctx.HandleEvent(c.element, e)
		}
	}
	return false
}
