package uui

import (
	"strings"
	"unicode/utf8"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"
)

// TextInput is a single-line editable field. It claims keyboard focus on click
// (coordinated via App.SetFocus/ClearFocus, which drive SDL_StartTextInput so
// IME/compose events arrive) and rebuilds its glyph cache whenever Text mutates
// so Draw stays a single texture copy.
type TextInput struct {
	Rect        sdl.Rect // logical (design) coords
	Font        *ttf.Font
	Text        string
	Placeholder string
	app         *App
	focused     bool
	tex         *sdl.Texture
	OnChange    func(string)
	OnSubmit    func(string)
}

func NewTextInput(app *App, r *sdl.Renderer, font *ttf.Font, placeholder string, x, y, w, h int32) (*TextInput, error) {
	t := &TextInput{
		Rect:        sdl.Rect{X: x, Y: y, W: w, H: h},
		Font:        font,
		Placeholder: placeholder,
		app:         app,
	}
	if err := t.RebuildTex(r); err != nil {
		return nil, err
	}
	return t, nil
}

// RebuildTex rasterizes the current Text (or Placeholder when empty) and swaps
// it in only on success, so a transient rasterize failure leaves the prior
// glyph cache in place rather than blanking the field. Call after every
// mutation; never on the draw path.
func (t *TextInput) RebuildTex(r *sdl.Renderer) error {
	s := t.Text
	col := sdl.Color{R: 220, G: 220, B: 220, A: 255}
	if s == "" {
		s = t.Placeholder
		col = sdl.Color{R: 130, G: 130, B: 130, A: 180}
	}
	if s == "" {
		if t.tex != nil {
			sdl.DestroyTexture(t.tex)
			t.tex = nil
		}
		return nil
	}
	tex, err := TextTexture(r, t.Font, s, col)
	if err != nil {
		return err
	}
	if t.tex != nil {
		sdl.DestroyTexture(t.tex)
	}
	t.tex = tex
	return nil
}

// Destroy frees the cached glyph texture (the widget-tree teardown name;
// see Close).
func (t *TextInput) Destroy() { t.Close() }

// Close frees the cached glyph texture; call when discarding a TextInput whose
// constructor succeeded, e.g. rolling back a partially built step.
func (t *TextInput) Close() {
	if t.tex != nil {
		tex := t.tex
		t.tex = nil
		destroyTexture(tex)
	}
}

// setFocused flips the focused flag; called only by App.SetFocus/ClearFocus so
// they stay the single source of truth for SDL text-input state.
func (t *TextInput) setFocused(b bool) { t.focused = b }

// appendText is split out as a pure helper so the rune/byte handling is unit
// testable without a renderer.
func appendText(t *TextInput, s string) {
	if s == "" {
		return
	}
	t.Text += s
}

// backspaceRune trims one Unicode code point (not one byte) off the end.
func backspaceRune(t *TextInput) {
	if t.Text == "" {
		return
	}
	_, n := utf8.DecodeLastRuneInString(t.Text)
	t.Text = t.Text[:len(t.Text)-n]
}

// Handle routes input events. Character entry is driven from KEYDOWN rather
// than SDL_TEXTINPUT: the sdl2-compat/Wayland text-input path drops events
// after the first character, while KEYDOWN is reliable. Clicks claim focus;
// Backspace, Enter (submit), Escape (blur) and Ctrl+V (paste) are key-handled.
func (t *TextInput) Handle(e sdl.Event) {
	switch e.Type() {
	case sdl.EventMouseButtonUp:
		m := e.Button()
		if m.Button == uint8(sdl.ButtonLeft) && Hit(m.X, m.Y, t.Rect) {
			t.app.SetFocus(t)
		}
	case sdl.EventKeyDown:
		k := e.Key()
		t.handleKey(&k)
	}
}

// handleKey processes one key-down event. Anything that changes the text runs
// through the common OnChange + rebuild tail. Handle only forwards
// EventKeyDown, so no redundant Type guard here.
func (t *TextInput) handleKey(ev *sdl.KeyboardEvent) {
	sym, mod := ev.Key, ev.Mod
	switch {
	case sym == sdl.KeycodeBackspace:
		backspaceRune(t)
	case sym == sdl.KeycodeReturn || sym == sdl.KeycodeKpEnter:
		if t.OnSubmit != nil {
			t.OnSubmit(t.Text)
		}
		return
	case sym == sdl.KeycodeEscape:
		t.app.ClearFocus()
		return
	case sym == 'v' && mod&sdl.KeymodCtrl != 0:
		clip := sdl.GetClipboardText()
		appendText(t, strings.NewReplacer("\n", "", "\r", "").Replace(clip))
	default:
		appendText(t, keyToChar(sym, sdl.Keymod(mod)))
	}
	if t.OnChange != nil {
		t.OnChange(t.Text)
	}
	_ = t.RebuildTex(t.app.Renderer) // tolerate: the prior texture is retained on failure
}

// keyToChar maps a KEYDOWN keysym to the character to insert (US layout).
// Covers the ASCII characters that occur in filesystem paths; anything else
// returns "" (ignored).
func keyToChar(sym sdl.Keycode, mod sdl.Keymod) string {
	shift := mod&sdl.KeymodShift != 0
	switch {
	case sym >= 'a' && sym <= 'z':
		c := byte(sym)
		if shift {
			c -= 32 // uppercase
		}
		return string(c)
	case sym >= '0' && sym <= '9':
		if !shift {
			return string(byte(sym))
		}
		return string(")!@#$%^&*("[sym-'0'])
	case sym == sdl.KeycodeSpace:
		return " "
	case sym == sdl.KeycodeSlash:
		return "/"
	case sym == sdl.KeycodePeriod:
		return "."
	case sym == sdl.KeycodeMinus:
		if shift {
			return "_"
		}
		return "-"
	case sym == sdl.KeycodeGrave:
		if shift {
			return "~"
		}
		return "`"
	case sym == sdl.KeycodeBackslash:
		return `\`
	case sym == sdl.KeycodeSemicolon:
		if shift {
			return ":"
		}
		return ";"
	}
	return ""
}

// Draw renders the field: a dark rounded panel, the glyph texture left-padded
// and vertically centred, and a 2px blinking caret at the end of the text while
// focused. Blink phase is GetTicks()%1000<500 so it costs zero state.
func (t *TextInput) Draw(r *sdl.Renderer, scale float32) {
	dst := Phys(t.Rect.X, t.Rect.Y, t.Rect.W, t.Rect.H, scale)
	RoundRect(r, dst, int32(6*scale), sdl.Color{R: 0, G: 0, B: 0, A: 168}, sdl.Color{R: 120, G: 120, B: 120, A: 90})

	if t.tex == nil {
		return
	}
	tw, th := texSize(t.tex)
	padX := int32(10 * scale)
	tx := dst.X + padX
	ty := dst.Y + (dst.H-th)/2
	_ = copyTex(r, t.tex, nil, &sdl.Rect{X: tx, Y: ty, W: tw, H: th})

	if t.focused && sdl.GetTicks()%1000 < 500 {
		// Caret sits at the end of the actual text; for an empty field that's the
		// start of the input area (placeholder glyphs don't move it).
		curX := tx
		if t.Text != "" {
			curX = tx + tw
		}
		_ = sdl.SetRenderDrawColor(r, 220, 220, 220, 230)
		_ = fillRect(r, &sdl.Rect{X: curX, Y: ty, W: 2, H: th})
	}
}
