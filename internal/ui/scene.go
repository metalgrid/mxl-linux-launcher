package ui

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"sync"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/jupiterrider/purego-sdl3/ttf"

	"github.com/metalgrid/mxl-linux-launcher/pkg/uui"

	"github.com/metalgrid/mxl-linux-launcher/assets"
	"github.com/metalgrid/mxl-linux-launcher/internal/launcher"
	"github.com/metalgrid/mxl-linux-launcher/internal/theme"
	"github.com/metalgrid/mxl-linux-launcher/internal/wizard"
)

// BuildScene assembles the launcher's main view in three phases: rasterize
// the font set, construct the mainScene the open* actions hang off, then
// assemble the layout tree from the named builders. Behavior is the
// pre-extraction BuildScene verbatim — only the closure wiring moved onto
// methods.
func BuildScene(ctx context.Context, a *uui.App, cfg *launcher.Config, picker uui.FilePicker, version string) ([]uui.Widget, error) {
	fonts, err := loadSceneFonts(a)
	if err != nil {
		return nil, err
	}
	s := &mainScene{ctx: ctx, app: a, cfg: cfg, picker: picker, fontSet: fonts}
	r := a.Renderer
	fsys := assets.FS()

	header, versionLbl, err := s.buildHeader(version)
	if err != nil {
		return nil, err
	}
	buttonSkin, err := loadMainButtonSkin(r, fsys)
	if err != nil {
		return nil, err
	}
	navRow, err := s.buildNav(buttonSkin)
	if err != nil {
		return nil, err
	}
	news, err := newNewsFeed(ctx, r, a.Scale, fonts.roboto15.Font, fonts.roboto14.Font, fonts.roboto12.Font)
	if err != nil {
		return nil, err
	}
	footer, err := s.buildFooter(buttonSkin)
	if err != nil {
		return nil, err
	}

	// --- foreground layout: a column of rows over the 900×600 design canvas.
	// Background + shade bars stay absolute (drawn first, behind). Sizes are
	// real (layout uses them for packing); positions are 0 — the engine places
	// everything, and the mouse fix (App.mouseScale) still maps input to these
	// design-space rects.
	root := uui.NewFillCol()
	root.Gap = 12
	root.Add(header, 0).
		Add(navRow, 0).
		Add(news, 0).
		Add(uui.NewSpacer(), 1). // pushes the footer to the bottom
		Add(footer, 0)

	bg, err := uui.NewImage(r, fsys, "background.png", 0, 0, designW, designH)
	if err != nil {
		return nil, err
	}
	return []uui.Widget{
		bg,
		&uui.Fill{X: 0, Y: 0, W: designW, H: designH, Col: sdl.Color{A: 76}},
		&uui.Fill{X: 0, Y: 0, W: designW, H: 38, Col: sdl.Color{A: 85}},
		&uui.Fill{X: 0, Y: 472, W: designW, H: 128, Col: sdl.Color{A: 110}},
		versionLbl,
		root,
	}, nil
}

// fontSet is the main scene's rasterized font set: every face and size
// BuildScene and its modals use, loaded once at construction.
type fontSet struct {
	roboto8        *uui.Font
	roboto12       *uui.Font
	roboto14       *uui.Font
	roboto15       *uui.Font
	roboto18       *uui.Font
	btnDisplay     *uui.Font
	versionDisplay *uui.Font
	faSolid18      *uui.Font
	faBrands18     *uui.Font
}

// loadSceneFonts rasterizes the scene's font set. Error and resource handling
// match the pre-extraction BuildScene: App.Font owns the cache, so a failure
// returns early and leaves already-opened faces to app teardown.
func loadSceneFonts(a *uui.App) (fontSet, error) {
	roboto := "fonts/RobotoCondensed.ttf"
	faSolid := "fonts/fa-solid-900.ttf"
	faBrands := "fonts/fa-brands-400.ttf"
	display := "fonts/metamorphous.otf" // Metamorphous (OFL 1.1): the Exocet stand-in

	roboto8, err := a.Font(roboto, 8)
	if err != nil {
		return fontSet{}, err
	}
	roboto12, err := a.Font(roboto, 12)
	if err != nil {
		return fontSet{}, err
	}
	roboto14, err := a.Font(roboto, 14)
	if err != nil {
		return fontSet{}, err
	}
	roboto15, err := a.Font(roboto, 15)
	if err != nil {
		return fontSet{}, err
	}
	roboto18, err := a.Font(roboto, 18)
	if err != nil {
		return fontSet{}, err
	}
	// Display sizes are set below Metamorphous' point metrics so its tall
	// ascent/descent boxes stay inside the 34px buttons; bolded because the
	// single Regular weight reads thin at these sizes.
	btnDisplay, err := a.Font(display, 19)
	if err != nil {
		return fontSet{}, err
	}
	btnDisplay.Bold(true)
	versionDisplay, err := a.Font(display, 12)
	if err != nil {
		return fontSet{}, err
	}
	versionDisplay.Bold(true)
	faSolid18, err := a.Font(faSolid, 18)
	if err != nil {
		return fontSet{}, err
	}
	faBrands18, err := a.Font(faBrands, 18)
	if err != nil {
		return fontSet{}, err
	}
	return fontSet{
		roboto8:        roboto8,
		roboto12:       roboto12,
		roboto14:       roboto14,
		roboto15:       roboto15,
		roboto18:       roboto18,
		btnDisplay:     btnDisplay,
		versionDisplay: versionDisplay,
		faSolid18:      faSolid18,
		faBrands18:     faBrands18,
	}, nil
}

// mainScene is the constructed main view's shared state: the toolkit handles,
// the rasterized font set, and the footer widgets (psb, ver) that the open*
// methods refresh after they mutate the config (wizard finish records a new
// install; the scroll menu switches the release channel). ver is assigned by
// buildFooter AFTER psb is wired — safe because the psb hooks are methods
// that dereference s.ver only at click time, exactly like the forward-declared
// closures they replace.
type mainScene struct {
	ctx     context.Context
	app     *uui.App
	cfg     *launcher.Config
	picker  uui.FilePicker
	fontSet fontSet
	ver     *modVersionLabel
	psb     *playSetupButton
}

// openWizard opens the setup wizard, built fresh on each open so it reflects
// the latest config (the wizard may have just populated new paths). On
// completion it refreshes the version line.
func (s *mainScene) openWizard() {
	w, err := buildWizard(s.ctx, s.app, s.cfg, s.picker, func() { s.ver.Refresh() })
	if err != nil {
		fmt.Fprintln(os.Stderr, "wizard:", err)
		return
	}
	s.app.OpenModal(w)
}

// openSettings opens the preferences popup; its Setup entry closes the popup
// and chains into the wizard.
func (s *mainScene) openSettings() {
	p, err := buildSettingsPopup(s.ctx, s.app, s.cfg, s.fontSet.roboto18.Font, s.fontSet.roboto14.Font,
		func() { s.app.CloseModal(); s.openWizard() })
	if err != nil {
		fmt.Fprintln(os.Stderr, "settings:", err)
		return
	}
	s.app.OpenModal(p)
}

// openScrollMenu opens the scroll-button menu anchored above (x, y): channel
// switch plus entries to the wizard and the preferences popup. The channel
// item is written back through the same save() path as the (now removed)
// settings checkbox and refreshes widgets that mirror config state. beta is
// captured when the MENU OPENS, not at item-click time, so the toggle always
// flips the channel state the menu was opened with.
func (s *mainScene) openScrollMenu(x, y int32) {
	beta := s.cfg.Channel == launcher.ChannelBeta
	entries := []uui.MenuItem{{
		Label: map[bool]string{true: "Install stable", false: "Install beta"}[beta],
		OnClick: func() {
			if beta {
				s.cfg.Channel = launcher.ChannelPublic
			} else {
				s.cfg.Channel = launcher.ChannelBeta
			}
			if err := launcher.SaveConfig(s.cfg); err != nil {
				fmt.Fprintln(os.Stderr, "config save:", err)
			}
			s.ver.Refresh()
		},
	}, {
		Label:   "Settings",
		OnClick: s.openWizard,
	}, {
		Label:   "Preferences",
		OnClick: s.openSettings,
	}}
	if err := s.app.OpenContextMenuAbove(s.fontSet.roboto14.Font, entries, x, y); err != nil {
		fmt.Fprintln(os.Stderr, "context menu:", err)
	}
}

// openUpdateModal starts the channel-update flow from the version label's
// resolved manifest; the label refreshes once the update records its result.
func (s *mainScene) openUpdateModal() {
	err := openMXLUpdate(s.ctx, s.app, s.cfg, s.ver,
		s.fontSet.roboto18.Font, s.fontSet.roboto14.Font, s.fontSet.roboto12.Font,
		func() { s.ver.Refresh() })
	if err != nil {
		fmt.Fprintln(os.Stderr, "update:", err)
	}
}

// latest exposes the version label's resolved channel tag (and readiness) to
// playSetupButton; reads s.ver at call time so the footer construction order
// (psb before ver) keeps working.
func (s *mainScene) latest() (string, bool) {
	return s.ver.Latest()
}

// buildHeader rasterizes the corner version line and the header row. The
// version label sits absolute in the top-left corner (like the shade bars) —
// it is returned separately for the scene slice, not packed into the row; the
// header row is just the centred logo now — the redundant top cog is gone.
// version comes from the build (git describe); dev builds report "dev".
func (s *mainScene) buildHeader(version string) (*uui.Row, *uui.Label, error) {
	r := s.app.Renderer
	fsys := assets.FS()
	versionLbl, err := uui.NewLabel(r, s.fontSet.roboto8.Font, version, theme.Muted, 6, 12)
	if err != nil {
		return nil, nil, err
	}
	logo, err := uui.LoadAnimatedGIF(r, fsys, "logo.gif", 0, 0, 388, 134)
	if err != nil {
		return nil, nil, err
	}
	header := uui.NewRow().Add(logo, 0)
	header.Justify = uui.JustifyCenter
	return header, versionLbl, nil
}

// buildNav builds the social nav strip (icon + label, centred in each pill).
// Click opens the URL; the range variable is per-iteration, so each button's
// closure captures its own entry's URL.
func (s *mainScene) buildNav(buttonSkin *uui.ButtonSkin) (*uui.Row, error) {
	r := s.app.Renderer
	nav := []struct {
		font  *ttf.Font
		glyph rune
		label string
		url   string
	}{
		{s.fontSet.faSolid18.Font, faComment, "Forums", "https://forum.median-xl.com/"},
		{s.fontSet.faSolid18.Font, faBook, "Documentation", "https://docs.median-xl.com/"},
		{s.fontSet.faBrands18.Font, faDiscord, "Discord", "https://discord.gg/medianxl"},
		{s.fontSet.faBrands18.Font, faReddit, "Reddit", "https://www.reddit.com/r/MedianXL/"},
		{s.fontSet.faBrands18.Font, faPatreon, "Patreon", "https://www.patreon.com/medianxl"},
	}
	navRow := uui.NewRow()
	navRow.Justify = uui.JustifyCenter
	navRow.Gap = 12
	for _, n := range nav {
		b, err := uui.NewButton(r, s.fontSet.roboto14.Font, n.label, 0, 0, 150, 32)
		if err != nil {
			return nil, err
		}
		iconTex, err := uui.TextTexture(r, n.font, string(n.glyph), theme.Muted)
		if err != nil {
			return nil, err
		}
		b.Icon = iconTex
		b.Skin = buttonSkin
		b.OnClick = func() { launcher.OpenURL(s.ctx, n.url) }
		navRow.Add(b, 0)
	}
	return navRow, nil
}

// buildFooter assembles the footer strip: the scroll menu button, the
// PLAY/UPDATE/SETUP cluster with the version drift line beneath it, and the
// centering pad. It preserves the original wiring order — s.psb exists before
// s.ver is assigned — because the psb hooks are method values that
// dereference s.ver only at click time.
func (s *mainScene) buildFooter(buttonSkin *uui.ButtonSkin) (*uui.Row, error) {
	r := s.app.Renderer
	fsys := assets.FS()

	// Footer: empty left, then settings + PLAY (with the version label) on the
	// right. The PLAY/SETUP button flips based on whether Median XL is found.
	playBtn, err := uui.NewButton(r, s.fontSet.btnDisplay.Font, "P L A Y", 0, 0, 194, 34)
	if err != nil {
		return nil, err
	}
	playBtn.Primary = true
	playBtn.Skin = buttonSkin
	setupBtn2, err := uui.NewButton(r, s.fontSet.btnDisplay.Font, "UPDATE", 0, 0, 194, 34)
	if err != nil {
		return nil, err
	}
	setupBtn2.Primary = true
	setupBtn2.Skin = buttonSkin
	updateBtn2, err := uui.NewButton(r, s.fontSet.btnDisplay.Font, "U P D A T E", 0, 0, 194, 34)
	if err != nil {
		return nil, err
	}
	updateBtn2.Primary = true
	updateBtn2.Skin = buttonSkin
	s.psb = &playSetupButton{
		ctx:        s.ctx,
		app:        s.app,
		play:       playBtn,
		updateBtn:  updateBtn2,
		setup:      setupBtn2,
		cfg:        s.cfg,
		openSetup:  s.openWizard,
		latest:     s.latest,
		openUpdate: s.openUpdateModal,
	}
	vl, err := newModVersionLabel(s.ctx, r, s.fontSet.versionDisplay.Font, theme.Amber, s.cfg)
	if err != nil {
		return nil, err
	}
	s.ver = vl
	// Explicit AlignCenter: NewCol defaults to AlignFill, which stretched the
	// button to the version line's width whenever the drift text ran wide.
	// The box divides by the CONSTRUCTION-TIME rasterization scale, not the
	// live one (see versionLabelBox).
	vlBox := newVersionLabelBox(s.ver, s.app.Scale)
	playCluster := uui.NewCol().Add(s.psb, 0, uui.AlignCenter).Add(vlBox, 0, uui.AlignCenter)
	scrollIcon, err := uui.NewImage(r, fsys, "ui/scroll-icon.png", 0, 0, 34, 34)
	if err != nil {
		return nil, err
	}
	scrollButton := uui.NewIconButton(scrollIcon.Tex, 0, 0, 34, 34)
	scrollButton.OnClick = func() {
		// Pop over the button: menu bottom pinned to the tile's top edge,
		// growing upward (explicit direction, not an availability heuristic).
		// The Rect is read at CLICK time, live post-layout — never precomputed.
		rc := scrollButton.Rect
		s.openScrollMenu(rc.X, rc.Y)
	}
	// Footer group: [scroll][cluster][pad=scroll] centered as a whole — the
	// pad absorbs the scroll's left mass so the BUTTON lands exactly on the
	// window center, and the tile stays pinned 12px left of the cluster
	// regardless of version text.
	footerGroup := uui.NewRow().
		Add(scrollButton, 0).
		Add(playCluster, 0).
		Add(&uui.FixedSpacer{W: scrollButton.Rect.W}, 0)
	footerGroup.Gap = 12

	footer := uui.NewRow().
		Add(footerGroup, 0, uui.AlignEnd)
	footer.Justify = uui.JustifyCenter
	footer.Cross = uui.AlignEnd
	return footer, nil
}

func loadMainButtonSkin(r *sdl.Renderer, fsys fs.FS) (*uui.ButtonSkin, error) {
	const (
		asset  = "ui/button.webp"
		stateH = int32(59)
	)
	// The official @2x sprite rows are regular, pressed, and hover. A
	// one-pixel vertical center keeps the ornamental corners intact while the
	// center stretches.
	insets := uui.NineSliceInsets{Left: 44, Top: 29, Right: 44, Bottom: 29}
	load := func(row int32) (*uui.NineSlice, error) {
		return uui.LoadNineSliceRegion(r, fsys, asset,
			sdl.Rect{X: 0, Y: row * stateH, W: 211, H: stateH}, insets, 2)
	}

	regular, err := load(0)
	if err != nil {
		return nil, err
	}
	pressed, err := load(1)
	if err != nil {
		regular.Close()
		return nil, err
	}
	hover, err := load(2)
	if err != nil {
		regular.Close()
		pressed.Close()
		return nil, err
	}
	return &uui.ButtonSkin{
		Normal: regular, Hover: hover, Pressed: pressed,
		Primary: regular, PrimaryHover: hover, PrimaryPressed: pressed,
	}, nil
}

// settingToggle describes one opt-in checkbox in the settings popup: a label,
// the current value, and the handler that applies (and persists) a change.
type settingToggle struct {
	label string
	get   func() bool
	set   func(on bool)
}

// mainButton states for the footer's primary button.
const (
	modePlay   = iota // launch the installed mod
	modeUpdate        // install exists but the selected channel offers a newer tag
	modeSetup         // no install; open the wizard
)

// mainButtonMode derives the state. keptTag=="" means "channel unknown yet";
// until the channel resolves, an existing install reads PLAY rather than nagging.
func mainButtonMode(installed bool, installedTag, latestTag string) int {
	if !installed {
		return modeSetup
	}
	if latestTag != "" && installedTag != "" && latestTag != installedTag {
		return modeUpdate
	}
	return modePlay
}

// playSetupButton renders the footer's primary button as one of three states:
// PLAY (launch), UPDATE (pull the selected channel over the existing install)
// and SETUP (open the wizard). All three share the same rect.
type playSetupButton struct {
	ctx                    context.Context
	app                    *uui.App
	play, updateBtn, setup *uui.Button
	cfg                    *launcher.Config
	openSetup              func()
	openUpdate             func() // starts the channel-update flow (nil => fall back to setup)
	latest                 func() (string, bool)
}

func (b *playSetupButton) Size() (int32, int32) { return 194, 34 }
func (b *playSetupButton) SetRect(r sdl.Rect) {
	b.play.SetRect(r)
	b.updateBtn.SetRect(r)
	b.setup.SetRect(r)
}

func (b *playSetupButton) active() *uui.Button {
	switch mainButtonMode(launcher.IsValidMedianXL(b.cfg.MedianXLDir), b.cfg.MXLVersion, b.latestTag()) {
	case modePlay:
		if b.play.OnClick == nil {
			b.play.OnClick = func() { launcher.LaunchGame(b.ctx, b.app, b.cfg) }
		}
		return b.play
	case modeUpdate:
		if b.updateBtn.OnClick == nil {
			if b.openUpdate != nil {
				b.updateBtn.OnClick = b.openUpdate
			} else {
				b.updateBtn.OnClick = b.openSetup
			}
		}
		return b.updateBtn
	default:
		if b.setup.OnClick == nil {
			b.setup.OnClick = b.openSetup
		}
		return b.setup
	}
}

// latestTag returns the resolved channel tag via the injected hook.
func (b *playSetupButton) latestTag() string {
	if b.latest == nil {
		return ""
	}
	tag, _ := b.latest()
	return tag
}

func (b *playSetupButton) Handle(e sdl.Event)               { b.active().Handle(e) }
func (b *playSetupButton) Draw(r *sdl.Renderer, sc float32) { b.active().Draw(r, sc) }
func (b *playSetupButton) PointerAt(x, y float32) bool      { return b.active().PointerAt(x, y) }

// Destroy releases both state buttons' textures when the owning tree tears
// down; uui.Destroy finds this via the Destroyer convention.
func (b *playSetupButton) Destroy() {
	b.play.Destroy()
	b.setup.Destroy()
}

// modVersionLabel is the gold version line under PLAY. It shows the installed
// mod tag from config; when nothing is installed it falls back to the latest
// tag for the configured channel. That fallback manifest is fetched on a
// goroutine at construction (and restarted by Refresh) and applied during
// Draw on the render thread, so scene construction never blocks on the network.
//
// Threading: cfg is dereferenced only from main-thread entry points
// (constructor, Refresh, Draw); the fetch goroutine communicates exclusively
// through the mutex-guarded fields below.
type modVersionLabel struct {
	lbl  *uui.Label
	r    *sdl.Renderer
	font *ttf.Font
	col  sdl.Color
	ctx  context.Context // bounds the background manifest fetch
	cfg  *launcher.Config

	// Test seams (the StatusRow/ProgressBar makeTex convention): nil falls
	// through to the SDL paths.
	makeTex func(text string) (*sdl.Texture, error)
	fetch   func(channel string) (string, error)

	shown string // text currently baked into lbl.Tex; main thread only

	mu       sync.Mutex
	gen      int                // fetch generation; bumped by beginFetch, stale dropped
	pending  string             // fetched latest tag for the current generation
	manifest *launcher.Manifest // manifest behind pending, same generation rules
	ready    bool
}

func newModVersionLabel(ctx context.Context, r *sdl.Renderer, f *ttf.Font, col sdl.Color, cfg *launcher.Config) (*modVersionLabel, error) {
	lbl, err := uui.NewLabel(r, f, cfg.MXLVersion, col, 0, 0)
	if err != nil {
		return nil, err
	}
	v := &modVersionLabel{lbl: lbl, r: r, font: f, col: col, ctx: ctx, cfg: cfg, shown: cfg.MXLVersion}
	v.spawnFetch()
	return v, nil
}

func (v *modVersionLabel) Size() (int32, int32) { return v.lbl.Size() }

// versionBoxW is the fixed logical width reserved for the version line: wide
// enough for the longest realistic drift pair ("BETA-2.15.0-rc1 (installed:
// 2.13.5)"), constant so the footer cluster — and the scroll button beside
// it — never shift when the text changes.
const versionBoxW = 300

// versionLabelBox wraps the version label with that fixed logical width and
// centers the glyphs inside. Needed because Label textures are physical-
// resolution: feeding their size into logical layout inflated the cluster by
// the display scale (moving the scroll button, skewing the centering).
type versionLabelBox struct {
	uui.Widget
	inner *modVersionLabel
	scale float32 // scale the textures were rasterized with
	rect  sdl.Rect
}

func newVersionLabelBox(v *modVersionLabel, scale float32) *versionLabelBox {
	return &versionLabelBox{Widget: v, inner: v, scale: scale}
}

// Size reports the FIXED box width; height follows the live texture so the
// cluster row reserves the right vertical space.
func (b *versionLabelBox) Size() (int32, int32) {
	_, th := b.inner.Size()
	return versionBoxW, int32(float32(th) / b.scale)
}

func (b *versionLabelBox) SetRect(r sdl.Rect) { b.rect = r }

// Draw centers the glyphs against their LIVE texture size: the texture is
// swapped whenever the text changes (drift vs plain tag), so a width captured
// at construction would go stale and shove long lines off-center.
func (b *versionLabelBox) Draw(r *sdl.Renderer, scale float32) {
	tw, _ := b.inner.Size()
	textW := int32(float32(tw) / b.scale)
	b.inner.SetRect(sdl.Rect{X: b.rect.X + centerOffset(b.rect.W, textW), Y: b.rect.Y})
	b.inner.Draw(r, scale)
}

// centerOffset is the left offset centering textW inside boxW (never negative:
// an over-wide line overflows symmetrically rather than clipping left).
func centerOffset(boxW, textW int32) int32 {
	off := (boxW - textW) / 2
	if off < 0 {
		return 0
	}
	return off
}
func (v *modVersionLabel) SetRect(rc sdl.Rect) { v.lbl.SetRect(rc) }
func (v *modVersionLabel) Handle(e sdl.Event)  { v.lbl.Handle(e) }

// Refresh re-syncs the label from config — a channel switch or a freshly
// recorded install — and restarts the latest-tag fetch. Main thread only.
func (v *modVersionLabel) Refresh() {
	v.spawnFetch()
	v.applyDesired()
}

// desiredText decides what the label shows. The installed tag wins while it
// matches the channel's offer; when they drift — the normal state right after
// switching channels — both are shown so the line stays truthful AND explains
// why PLAY reads UPDATE.
func (v *modVersionLabel) desiredText() string {
	installed := v.cfg.MXLVersion // main-thread read (Draw/Refresh/constructor)
	latest, ready := v.Latest()
	switch {
	case installed == "":
		if ready {
			return latest
		}
		return ""
	case !ready || latest == installed:
		return installed
	default:
		return latest + " (installed: " + installed + ")"
	}
}

// applyDesired swaps the texture when the desired text changed. The
// replacement is built before the old texture is freed, and shown is committed
// only on success — a rasterize failure leaves the prior line up and retries
// on a later frame.
func (v *modVersionLabel) applyDesired() {
	want := v.desiredText()
	if want == v.shown {
		return
	}
	tex, err := v.rasterize(want)
	if err != nil {
		return
	}
	if v.lbl.Tex != nil {
		sdl.DestroyTexture(v.lbl.Tex)
	}
	v.lbl.Tex = tex
	v.shown = want
}

func (v *modVersionLabel) rasterize(text string) (*sdl.Texture, error) {
	if v.makeTex != nil {
		return v.makeTex(text)
	}
	return uui.TextTexture(v.r, v.font, text, v.col)
}

func (v *modVersionLabel) Draw(r *sdl.Renderer, sc float32) {
	v.applyDesired()
	v.lbl.Draw(r, sc)
}

// spawnFetch starts one background resolve of the channel's latest tag,
// bumping the generation so an in-flight older resolve can no longer commit.
func (v *modVersionLabel) spawnFetch() {
	g := v.beginFetch()
	channel := v.cfg.Channel // snapshotted on the UI thread: no race with toggles
	go v.resolveFetch(g, channel)
}

// beginFetch opens a new generation and marks it unresolved. Main thread only.
func (v *modVersionLabel) beginFetch() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.gen++
	v.pending = ""
	v.ready = false
	return v.gen
}

// resolveFetch runs the channel lookup and hands the outcome to storeResolve.
func (v *modVersionLabel) resolveFetch(g int, channel string) {
	if v.fetch != nil {
		tag, _ := v.fetch(channel)
		v.storeResolve(g, tag)
		return
	}
	m, err := launcher.FetchManifest(v.ctx, channel)
	var tag string
	if err == nil {
		tag = m.Tag
	}
	v.storeResolved(g, tag, m)
}

func (v *modVersionLabel) storeResolve(g int, tag string) { v.storeResolved(g, tag, nil) }

// storeResolved commits a fetch result unless a newer generation superseded it.
// The generation check is what makes Refresh safe against in-flight resolves.
func (v *modVersionLabel) storeResolved(g int, tag string, m *launcher.Manifest) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if g != v.gen {
		return // superseded before this resolve finished
	}
	v.pending, v.manifest, v.ready = tag, m, true
}

// Latest returns the resolved latest tag for the selected channel, once a
// fetch has committed. Safe from any thread.
func (v *modVersionLabel) Latest() (string, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.pending, v.ready && v.pending != ""
}

// Manifest exposes the fetched manifest for the current generation; nil until
// a real (non-seam) fetch resolved. Same-thread discipline as Latest.
func (v *modVersionLabel) Manifest() *launcher.Manifest {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.manifest
}

// buildWizard assembles the 5-step setup wizard bound to cfg. OnFinish writes
// the chosen paths back to config; Cancel/Close dismisses. versionChanged, when
// non-nil, runs after those writes so widgets reflecting the config refresh.
func buildWizard(ctx context.Context, app *uui.App, cfg *launcher.Config, picker uui.FilePicker, versionChanged func()) (*uui.Wizard, error) {
	roboto := "fonts/RobotoCondensed.ttf"
	titleF, err := app.Font(roboto, 20)
	if err != nil {
		return nil, fmt.Errorf("wizard title font: %w", err)
	}
	bodyF, err := app.Font(roboto, 16)
	if err != nil {
		return nil, fmt.Errorf("wizard body font: %w", err)
	}
	smallF, err := app.Font(roboto, 12)
	if err != nil {
		return nil, fmt.Errorf("wizard small font: %w", err)
	}

	const pw, ph = int32(660), int32(460)
	px := (designW - pw) / 2
	py := (designH - ph) / 2
	cx, cy, cw := px+24, py+82, pw-48

	st := &wizard.SetupState{
		WinePrefix:      cfg.WinePrefix,
		DiabloIIDir:     cfg.DiabloIIDir,
		MedianXLDir:     cfg.MedianXLDir,
		PreferredMirror: cfg.PreferredMirror,
		Channel:         cfg.Channel,
		MXLVersion:      cfg.MXLVersion,
	}

	wineVer, err := wizard.NewWineVersionStep(ctx, app, bodyF.Font, smallF.Font, st, cx, cy, cw)
	if err != nil {
		return nil, err
	}
	prefix, err := wizard.NewPrefixStep(ctx, app, bodyF.Font, smallF.Font, st, picker, cx, cy, cw)
	if err != nil {
		return nil, err
	}
	d2, err := wizard.NewDiabloIIStep(ctx, app, bodyF.Font, smallF.Font, st, picker, cx, cy, cw)
	if err != nil {
		return nil, err
	}
	mxl, err := wizard.NewMedianXLStep(ctx, app, bodyF.Font, smallF.Font, st, cx, cy, cw)
	if err != nil {
		return nil, err
	}
	win7, err := wizard.NewWin7Step(ctx, app, bodyF.Font, smallF.Font, st, cx, cy, cw)
	if err != nil {
		return nil, err
	}

	w, err := uui.NewWizard(app, titleF.Font, bodyF.Font, smallF.Font, px, py, pw, ph,
		[]uui.Step{wineVer, prefix, d2, mxl, win7})
	if err != nil {
		return nil, err
	}
	// Dismissal cancels any running step operation (install, prefix create,
	// installer run, scans): Cancel is the documented escape hatch.
	steps := []uui.Step{wineVer, prefix, d2, mxl, win7}
	w.Closed = func() {
		for _, st := range steps {
			if a, ok := st.(interface{ Abort() }); ok {
				a.Abort()
			}
		}
		app.CloseModal()
	}
	w.OnFinish = func() {
		cfg.WinePrefix = st.WinePrefix
		cfg.DiabloIIDir = st.DiabloIIDir
		cfg.MedianXLDir = st.MedianXLDir
		cfg.PreferredMirror = st.PreferredMirror
		cfg.Channel = st.Channel
		cfg.MXLVersion = st.MXLVersion
		if err := launcher.SaveConfig(cfg); err != nil {
			fmt.Fprintln(os.Stderr, "config save:", err)
		}
		if versionChanged != nil {
			versionChanged()
		}
		app.CloseModal()
	}
	return w, nil
}

// buildSettingsPopup returns a settings modal showing the current config plus a
// Setup button that opens the wizard. Any widget failure is returned so the
// caller can report it without touching the current modal.
func buildSettingsPopup(ctx context.Context, a *uui.App, cfg *launcher.Config, titleF, bodyF *ttf.Font, openSetup func()) (*uui.Popup, error) {
	const (
		pw, ph = int32(460), int32(340)
	)
	x := (designW - pw) / 2
	y := (designH - ph) / 2
	r := a.Renderer

	children := []uui.Widget{}
	title, err := uui.NewLabel(r, titleF, "Settings", theme.Amber, x+20, y+18)
	if err != nil {
		return nil, fmt.Errorf("settings title: %w", err)
	}
	children = append(children, title)
	for i, line := range cfg.Describe() {
		l, err := uui.NewLabel(r, bodyF, line, sdl.Color{R: 200, G: 200, B: 200, A: 255}, x+20, y+58+int32(i*28))
		if err != nil {
			return nil, fmt.Errorf("settings line %d: %w", i, err)
		}
		children = append(children, l)
	}
	// Opt-in toggles, data-driven so adding one is a single descriptor entry.
	// Native Wayland blanks DISPLAY for the wine game process so it uses wine's
	// Wayland driver instead of XWayland. Virtual desktop boots wine into a
	// monitor-sized desktop with scaled DPI; disabling tears it down at once.
	chkY := y + 58 + int32(len(cfg.Describe()))*28 + 6
	save := func() {
		if err := launcher.SaveConfig(cfg); err != nil {
			fmt.Fprintln(os.Stderr, "config save:", err)
		}
	}
	toggles := []settingToggle{
		{
			label: "Launch in fullscreen",
			get:   func() bool { return cfg.Fullscreen },
			set:   func(on bool) { cfg.Fullscreen = on; save() },
		},
		{
			label: "Native Wayland mode (experimental)",
			get:   func() bool { return cfg.NativeWayland },
			set:   func(on bool) { cfg.NativeWayland = on; save() },
		},
		{
			label: "Use virtual desktop",
			get:   func() bool { return cfg.VirtualDesktop },
			set: func(on bool) {
				cfg.VirtualDesktop = on
				save()
				if !on && cfg.WinePrefix != "" {
					go func(prefix string) {
						if err := launcher.SetVirtualDesktop(ctx, prefix, false, 0, 0, 0); err != nil {
							fmt.Fprintln(os.Stderr, "virtual desktop off:", err)
						}
					}(cfg.WinePrefix)
				}
			},
		},
	}
	for i, tg := range toggles {
		chk, err := uui.NewCheckbox(r, bodyF, tg.label, tg.get(), x+20, chkY+int32(i*28), a.Scale)
		if err != nil {
			return nil, fmt.Errorf("settings toggle %q: %w", tg.label, err)
		}
		chk.OnChange = tg.set
		children = append(children, chk)
	}
	closeBtn, err := uui.NewButton(r, bodyF, "Close", x+pw-110, y+ph-50, 90, 34)
	if err != nil {
		return nil, fmt.Errorf("settings close button: %w", err)
	}
	setupBtn, err := uui.NewButton(r, bodyF, "Setup…", x+pw-220, y+ph-50, 90, 34)
	if err != nil {
		return nil, fmt.Errorf("settings setup button: %w", err)
	}
	children = append(children, closeBtn, setupBtn)

	// Unofficial graphics driver (d2gl-mxl) opt-in: only when Median XL is
	// installed. Enables extra customizations like HD fonts.
	if launcher.IsValidMedianXL(cfg.MedianXLDir) {
		installed := launcher.D2GLInstalled(cfg.MedianXLDir)
		label := "Install unofficial driver"
		if installed {
			label = "Restore stock driver"
		}
		d2glBtn, err := uui.NewButton(r, bodyF, label, x+20, y+ph-50, 200, 34)
		if err != nil {
			return nil, fmt.Errorf("settings d2gl button: %w", err)
		}
		if installed {
			d2glBtn.OnClick = func() {
				if e := launcher.RestoreD2GL(cfg.MedianXLDir); e != nil {
					fmt.Fprintln(os.Stderr, "d2gl restore:", e)
				}
				a.CloseModal()
			}
		} else {
			// Build the dialog before closing the settings modal: if construction
			// fails we report it and leave the current modal intact.
			d2glBtn.OnClick = func() {
				dlg, e := wizard.NewD2GLDialog(ctx, a, cfg)
				if e != nil {
					fmt.Fprintln(os.Stderr, "d2gl:", e)
					return
				}
				a.CloseModal()
				a.OpenModal(dlg)
			}
		}
		children = append(children, d2glBtn)
	}

	p := &uui.Popup{
		W:        designW,
		H:        designH,
		Panel:    sdl.Rect{X: x, Y: y, W: pw, H: ph},
		Children: children,
	}
	closeBtn.OnClick = func() { a.CloseModal() }
	setupBtn.OnClick = openSetup
	p.Close = func() { a.CloseModal() }
	return p, nil
}
