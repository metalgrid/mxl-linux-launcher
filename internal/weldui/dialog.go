package weldui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/metalgrid/weld"
	"github.com/metalgrid/weld/ui"
	"github.com/metalgrid/weld/ui/widget"
)

var (
	gold      = ui.Color{R: 218, G: 199, B: 163, A: 255}
	bronze    = ui.Color{R: 164, G: 140, B: 108, A: 255}
	parchment = ui.Color{R: 220, G: 191, B: 166, A: 255}
)

func controlStyle() widget.Style {
	style := widget.DefaultStyle()
	style.FontPath = "body"
	style.FontSize = 15
	style.Padding = 6
	style.TextColor = parchment
	style.BackgroundColor = ui.Color{R: 43, G: 32, B: 27, A: 255}
	style.SelectionColor = ui.Color{R: 106, G: 52, B: 37, A: 255}
	style.BorderRadius = 4
	return style
}

// A dialog owns one fixed input tree. Leaving a page retires its callbacks.
type dialog struct {
	ctx      context.Context
	cancel   context.CancelFunc
	w        *weld.Window
	dismiss  func()
	busy     bool
	children []placement
	message  *widget.Paragraph
}

func (s *session) dialog(title string) *dialog {
	ctx, cancel := context.WithCancel(s.ctx)
	d := &dialog{ctx: ctx, cancel: cancel, w: s.w, dismiss: s.back}
	heading := bodyStyle(19)
	heading.FontPath = "display"
	heading.TextColor = gold
	d.add(widget.NewLabel("dialog-title", title, heading), 22, 16, 576, 32)
	status := bodyStyle(14)
	status.TextColor = parchment
	d.message = widget.NewParagraph("dialog-status", "", status)
	d.message.SetMaxLines(2)
	d.add(d.message, 22, 354, 576, 46)
	return d
}

func (d *dialog) status(text string) { d.message.SetText(text) }

// Keep terminal results when progress updates temporarily fill the queue.
func (d *dialog) post(fn func()) {
	for d.ctx.Err() == nil {
		err := d.w.Post(func() error {
			if d.ctx.Err() == nil {
				fn()
			}
			return nil
		})
		if !errors.Is(err, weld.ErrQueueFull) {
			if err != nil && !errors.Is(err, weld.ErrWindowClosed) {
				log.Printf("dialog: %v", err)
			}
			return
		}
		select {
		case <-d.ctx.Done():
			return
		case <-time.After(16 * time.Millisecond):
		}
	}
}

func (d *dialog) add(e ui.Element, x, y, width, height float32) {
	d.children = append(d.children, placement{element: e, box: ui.Rect{X: x, Y: y, Width: width, Height: height}})
}
func (d *dialog) label(text string, x, y, width float32) *widget.Label {
	label := widget.NewLabel(ui.ID(fmt.Sprintf("dialog-label-%d", len(d.children))), text, bodyStyle(15))
	d.add(label, x, y, width, 24)
	return label
}
func (d *dialog) button(label string, x, y, width float32, click func()) *widget.Button {
	b := widget.NewButton(ui.ID(fmt.Sprintf("dialog-button-%d", len(d.children))), label, controlStyle(), func() {
		if d.ctx.Err() == nil {
			click()
		}
	})
	d.add(b, x, y, width, 34)
	return b
}

func (*dialog) ID() ui.ID { return "dialog" }
func (d *dialog) InputChildren(yield func(ui.Element, bool) bool) {
	for _, c := range d.children {
		if !yield(c.element, true) {
			return
		}
	}
}
func (d *dialog) Layout(ctx *ui.LayoutContext, bounds ui.Constraints) (ui.Size, error) {
	for _, c := range d.children {
		size := ui.Size{Width: c.box.Width, Height: c.box.Height}
		bounds := ui.Constraints{Min: size, Max: size}
		var err error
		if b, ok := c.element.(*widget.Button); ok {
			state := b.StateMetadata()
			style := controlStyle()
			if state.Disabled {
				style.TextColor = ui.Color{R: 140, G: 135, B: 130, A: 255}
			} else if state.Hover || state.Focus {
				style.BackgroundColor = style.SelectionColor
			}
			_, err = b.LayoutResolved(ctx, bounds, style)
		} else {
			_, err = c.element.Layout(ctx, bounds)
		}
		if err != nil {
			return ui.Size{}, fmt.Errorf("layout %s: %w", c.element.ID(), err)
		}
	}
	return (ui.Size{Width: 620, Height: 460}).Constrain(bounds), nil
}
func (d *dialog) Paint(ctx *ui.PaintContext) {
	ctx.Add(ui.PaintCommand{Type: ui.PaintRoundedRect, Rect: ui.Rect{Width: 620, Height: 460}, RoundedRect: ui.RoundedRect{Radius: 8}, Color: bronze})
	ctx.Add(ui.PaintCommand{Type: ui.PaintRoundedRect, Rect: ui.Rect{X: 1, Y: 1, Width: 618, Height: 458}, RoundedRect: ui.RoundedRect{Radius: 7}, Color: ui.Color{R: 18, G: 15, B: 14, A: 255}})
	for _, c := range d.children {
		child := ctx.Child(ui.Point{X: c.box.X, Y: c.box.Y})
		child.SetClip(ui.Rect{Width: c.box.Width, Height: c.box.Height})
		c.element.Paint(child)
		ctx.Append(child.Commands())
	}
}

func (d *dialog) at(p ui.Point) (ui.Element, ui.Point) {
	for i := len(d.children) - 1; i >= 0; i-- {
		c := d.children[i]
		if c.box.Contains(p) {
			return c.element, ui.Point{X: p.X - c.box.X, Y: p.Y - c.box.Y}
		}
	}
	return nil, ui.Point{}
}
func (d *dialog) CursorAt(p ui.Point) ui.Cursor {
	e, local := d.at(p)
	if cursor, ok := e.(ui.CursorProvider); ok {
		return cursor.CursorAt(local)
	}
	return ui.CursorDefault
}
func (d *dialog) HandleEvent(ctx *ui.EventContext, e ui.Event) bool {
	if d.ctx.Err() != nil {
		return false
	}
	switch e.Type {
	case ui.EventPointerMove, ui.EventPointerDown, ui.EventPointerUp, ui.EventMouseWheel:
		target, local := d.at(e.Pointer)
		if target == nil {
			return false
		}
		e.Target, e.Pointer = target.ID(), local
		return ctx.HandleEvent(target, e)
	}
	return false
}
