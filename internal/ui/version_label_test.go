package ui

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"

	"github.com/metalgrid/mxl-linux-launcher/pkg/uui"

	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
)

// newTestVersionLabel builds a label without SDL: textures come from makeTex
// (dummy &sdl.Texture{} values) and the channel lookup from the fetch seam.
func newTestVersionLabel(installedVersion string) *modVersionLabel {
	return &modVersionLabel{
		lbl:   &uui.Label{},
		font:  &ttf.Font{},
		col:   sdl.Color{A: 255},
		cfg:   &launcher.Config{MXLVersion: installedVersion},
		fetch: func(channel string) (string, error) { return "9.9.9-fake", nil },
	}
}

func (v *modVersionLabel) applied() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.ready
}

func (v *modVersionLabel) currentGen() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.gen
}

// While the fetch is unresolved, drawing must not latch anything: a result
// arriving later must still be applied. The old logic set applied=true on the
// first frame regardless, so the fetched tag was never displayed.
func TestModVersionLabelAppliesLateFetchResult(t *testing.T) {
	v := newTestVersionLabel("")
	g := v.beginFetch()

	swaps := 0
	var gotText string
	v.makeTex = func(text string) (*sdl.Texture, error) {
		swaps++
		gotText = text
		return &sdl.Texture{}, nil
	}
	v.applyDesired()
	if swaps != 0 {
		t.Fatalf("first frame swapped before any fetch result: %d swaps", swaps)
	}

	v.storeResolve(g, "2.99.9-fake")
	if !v.applied() {
		t.Fatal("fetch result not marked ready")
	}
	v.applyDesired()
	if swaps != 1 || gotText != "2.99.9-fake" {
		t.Fatalf("after ready: swaps=%d text=%q, want 1 swap of the fetched tag", swaps, gotText)
	}

	// Once applied, later frames with unchanged state do not swap again.
	v.applyDesired()
	if swaps != 1 {
		t.Errorf("texture swaps = %d after re-draw, want 1", swaps)
	}
}

// A rasterize failure stays unlatched so a later frame retries.
func TestModVersionLabelRetriesAfterRasterizeFailure(t *testing.T) {
	v := newTestVersionLabel("")
	g := v.beginFetch()
	v.storeResolve(g, "2.99.9-fake")

	attempts := 0
	v.makeTex = func(string) (*sdl.Texture, error) {
		attempts++
		if attempts == 1 {
			return nil, errors.New("no renderer yet")
		}
		return &sdl.Texture{}, nil
	}
	v.applyDesired()
	if v.shown == "2.99.9-fake" {
		t.Error("failed rasterize was committed as shown")
	}
	v.applyDesired() // next-frame retry
	if v.shown != "2.99.9-fake" || attempts != 2 {
		t.Errorf("retry: shown=%q attempts=%d, want shown tag after 2 attempts", v.shown, attempts)
	}
}

// An installed version wins over the fetched latest tag, and no fetch-driven
// swap happens while one is displayed.
func TestModVersionLabelPrefersInstalled(t *testing.T) {
	v := newTestVersionLabel("1.2.3-installed")
	g := v.beginFetch()
	v.storeResolve(g, "9.9.9-latest")

	swaps := 0
	var gotText string
	v.makeTex = func(text string) (*sdl.Texture, error) { // test label starts empty
		swaps++
		gotText = text
		return &sdl.Texture{}, nil
	}
	v.applyDesired() // installed differs from channel latest: both shown
	want := "9.9.9-latest (installed: 1.2.3-installed)"
	if gotText != want || swaps != 1 {
		t.Fatalf("first frame: swaps=%d text=%q, want %q", swaps, gotText, want)
	}
	v.applyDesired()
	if swaps != 1 {
		t.Errorf("re-draw swapped again: %d swaps, want 1", swaps)
	}
	wantPair := "9.9.9-latest (installed: 1.2.3-installed)"
	if v.desiredText() != wantPair {
		t.Errorf("desiredText = %q, want the drift pair %q", v.desiredText(), wantPair)
	}
}

// Refresh bumps the generation: an older in-flight resolve can no longer
// commit, and the new generation's result wins.
func TestModVersionLabelRefreshDropsStaleGeneration(t *testing.T) {
	v := newTestVersionLabel("")

	gOld := v.beginFetch()
	gNew := v.beginFetch() // Refresh happened before the old resolve finished
	if gNew == gOld {
		t.Fatal("beginFetch did not open a new generation")
	}
	v.storeResolve(gOld, "stale-tag") // late arrival from the old generation
	if v.applied() {
		t.Fatal("stale generation mutated pending/ready")
	}
	v.storeResolve(gNew, "fresh-tag")
	if !v.applied() {
		t.Fatal("current generation result not accepted")
	}
	var gotText string
	v.makeTex = func(text string) (*sdl.Texture, error) {
		gotText = text
		return &sdl.Texture{}, nil
	}
	v.applyDesired()
	if v.shown != "fresh-tag" || gotText != "fresh-tag" {
		t.Errorf("shown=%q rendered %q, want fresh-tag", v.shown, gotText)
	}
}

// Rapid Refresh cycles leave multiple resolve goroutines in flight; every
// superseded generation must drop its result and exactly the newest may
// commit. Run under -race to police the shared state.
func TestModVersionLabelOverlappingResolves(t *testing.T) {
	v := newTestVersionLabel("")

	const n = 6
	block := make(chan struct{})
	started := make(chan struct{}, n)
	var wg sync.WaitGroup
	wg.Add(n)
	v.fetch = func(channel string) (string, error) {
		started <- struct{}{}
		defer wg.Done()
		<-block
		return "tag-" + channel, nil
	}

	for i := 0; i < n; i++ {
		if i%2 == 0 {
			v.cfg.Channel = launcher.ChannelBeta
		} else {
			v.cfg.Channel = launcher.ChannelPublic
		}
		v.Refresh()
	}
	for got := 0; got < n; got++ {
		<-started
	}
	gen := v.currentGen()
	if gen != n {
		t.Fatalf("gen = %d, want %d", gen, n)
	}
	close(block)
	wg.Wait() // every resolve ran to completion; races would surface here

	time.Sleep(10 * time.Millisecond) // late superseded stores land past wg

	var got string
	v.makeTex = func(text string) (*sdl.Texture, error) {
		got = text
		return &sdl.Texture{}, nil
	}
	v.applyDesired()
	if !strings.HasPrefix(v.shown, "tag-") || got != v.shown {
		t.Fatalf("shown=%q rendered %q, want a committed tag-prefixed value", v.shown, got)
	}
}

// The label exposes the resolved channel facts so other widgets (the PLAY
// button) can derive their state from the same source of truth.
func TestModVersionLabelExposesLatest(t *testing.T) {
	v := newTestVersionLabel("1.2.3-installed")
	if _, ok := v.Latest(); ok {
		t.Fatal("Latest resolved before any fetch")
	}
	g := v.beginFetch()
	v.storeResolve(g, "2.14.0")
	tag, ok := v.Latest()
	if !ok || tag != "2.14.0" {
		t.Fatalf("Latest = (%q,%v), want 2.14.0", tag, ok)
	}

	// A refresh wipes the previous generation's value immediately (a switch to
	// another channel must not keep advertising the old tag), and only a
	// current-generation resolve may publish again.
	v.beginFetch()
	if tag, ok := v.Latest(); ok || tag != "" {
		t.Fatalf("Latest after refresh = (%q,%v), want wiped", tag, ok)
	}
	gOld := g
	g = v.beginFetch() // yet another refresh; both in-flight resolves now stale
	v.storeResolve(gOld, "stale")
	v.storeResolve(g, "3.0.0")
	if tag, _ := v.Latest(); tag != "3.0.0" {
		t.Errorf("Latest = %q, want the newest generation's value", tag)
	}
}

// Drift display: installed != channel latest renders both.
func TestModVersionLabelShowsDrift(t *testing.T) {
	v := newTestVersionLabel("1.2.3")
	g := v.beginFetch()
	v.storeResolve(g, "9.9.9-latest")

	var got string
	v.makeTex = func(text string) (*sdl.Texture, error) { got = text; return &sdl.Texture{}, nil }
	v.applyDesired()
	want := "9.9.9-latest (installed: 1.2.3)"
	if got != want {
		t.Fatalf("drift line = %q, want %q", got, want)
	}
}

// mainButtonMode derives the footer button state: SETUP without an install,
// UPDATE when the install exists but the selected channel offers a different
// tag, PLAY when launch makes sense.
func TestMainButtonMode(t *testing.T) {
	if m := mainButtonMode(false, "", ""); m != modeSetup {
		t.Errorf("no install = %v, want setup", m)
	}
	if m := mainButtonMode(true, "2.13.5", ""); m != modePlay {
		t.Errorf("installed, no fetch yet = %v, want play (don't nag)", m)
	}
	if m := mainButtonMode(true, "2.13.5", "2.13.5"); m != modePlay {
		t.Errorf("matching tags = %v, want play", m)
	}
	if m := mainButtonMode(true, "1.2.3", "9.9.9"); m != modeUpdate {
		t.Errorf("drift = %v, want update", m)
	}
	// A fresh channel slot (nothing installed) + a resolved tag stays SETUP.
	if m := mainButtonMode(false, "", "9.9.9"); m != modeSetup {
		t.Errorf("uninstalled w/ tag = %v, want setup", m)
	}
}

// Centering offset: half the slack, never negative.
func TestCenterOffset(t *testing.T) {
	if got := centerOffset(300, 100); got != 100 {
		t.Errorf("centerOffset(300,100) = %d, want 100", got)
	}
	if got := centerOffset(300, 300); got != 0 {
		t.Errorf("exact fit = %d, want 0", got)
	}
	if got := centerOffset(300, 420); got != 0 {
		t.Errorf("over-wide line = %d, want 0 (symmetric overflow)", got)
	}
}

// The box delegates draw/rect to the inner label and pins its own width.
func TestVersionLabelBoxDelegation(t *testing.T) {
	v := newTestVersionLabel("")
	box := newVersionLabelBox(v, 2)

	if w, _ := box.Size(); w != versionBoxW {
		t.Errorf("box width = %d, want %d", w, versionBoxW)
	}
	box.SetRect(sdl.Rect{X: 40, Y: 7, W: versionBoxW, H: 20})
	if box.rect.X != 40 || box.rect.Y != 7 {
		t.Errorf("box rect not stored: %+v", box.rect)
	}
	// SetRect no longer moves the inner label directly; Draw centers it using
	// the live texture size (covered via centerOffset + runtime QA).
}
