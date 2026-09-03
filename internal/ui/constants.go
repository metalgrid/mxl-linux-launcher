package ui

const (
	designW = 900
	designH = 600
)

func DesignW() int32 { return designW }

func DesignH() int32 { return designH }

// FontAwesome 6 Free code points for the navigation icons, rendered as glyphs
// through FreeType (no SVG rasterizer needed).
const (
	faComment rune = '\uf075' // forums (solid)
	faBook    rune = '\uf02d' // documentation (solid)
	faDiscord rune = '\uf392' // discord (brands)
	faReddit  rune = '\uf281' // reddit-alien (brands)
	faPatreon rune = '\uf3d9' // patreon (brands)
)
