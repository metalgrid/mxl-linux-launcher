package uui

import (
	"github.com/jupiterrider/purego-sdl3/sdl"
)

// destroyTexture frees a GPU texture. Indirection exists purely so
// resource-lifecycle tests can run without SDL (the makeTex convention);
// production always uses sdl.DestroyTexture.
var destroyTexture = func(t *sdl.Texture) { sdl.DestroyTexture(t) }

// Destroy releases every GPU texture the widget tree rooted at w owns, so a
// dismissed modal does not leak renderer memory per open. Container types
// recurse into their children; leaves free their own textures and nil the
// references, making Destroy idempotent and safe on partial construction.
//
// Custom widgets outside this package participate by implementing
// `Destroy()`; containers among them should forward to their children.
// Shared assets deliberately registered as widget fields (e.g. Button.Skin)
// are owned elsewhere and are NOT freed here.
func Destroy(w Widget) {
	if w == nil {
		return
	}
	switch t := w.(type) {
	case *Row:
		for _, c := range t.Cells {
			Destroy(c.Child)
		}
		return
	case *Col:
		for _, c := range t.Cells {
			Destroy(c.Child)
		}
		return
	case *FillCol:
		Destroy(&t.Col)
		return
	case *Popup:
		destroyAll(t.Children)
		return
	case *Wizard:
		t.destroyTree()
		return
	}
	// Leaf widgets own their textures: any type exposing a nil-safe Destroy()
	// participates. Composite widgets outside this package implement Destroy()
	// too, forwarding to their children.
	if d, ok := w.(interface{ Destroy() }); ok {
		d.Destroy()
	}
}

func destroyAll(ws []Widget) {
	for _, w := range ws {
		Destroy(w)
	}
}

// playForwarder adapts launcher-side composite widgets (e.g. the PLAY/SETUP
// pair sharing one rect) that merely forward to owned child widgets. Launcher
// types embed it and return their children, receiving container teardown for
// free instead of duplicating Destroy plumbing.
type playForwarder interface {
	children() []Widget
}

// destroyTree tears down everything the wizard allocated: chrome (nav
// buttons, progress bar, title/hint textures) and the live widget set of
// every step — steps hold all their widgets even when inactive, so walking
// only the current step's Body would leak the rest.
func (w *Wizard) destroyTree() {
	for _, b := range []*Button{w.back, w.next, w.cancel} {
		b.Destroy()
	}
	w.progress.Destroy()
	if w.titleTex != nil {
		destroyTexture(w.titleTex)
		w.titleTex = nil
	}
	if w.hintTex != nil {
		destroyTexture(w.hintTex)
		w.hintTex = nil
	}
	for _, s := range w.steps {
		destroyAll(s.Body())
	}
}
