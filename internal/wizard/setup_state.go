package wizard

import "path/filepath"

// SetupState is the shared, mutable state the setup-wizard steps read and write.
// It is seeded from the current Config when the wizard opens and written back
// to Config on Finish.
type SetupState struct {
	WinePrefix      string
	DiabloIIDir     string
	MedianXLDir     string
	MXLVersion      string
	PreferredMirror string // ""/"auto" = try all; else a mirror code (de2, us1, ...)
	Channel         string // launcher.ChannelPublic / ChannelBeta; picks the manifest
}

// medianXLDirFor returns the conventional median-xl folder for a Diablo II
// install dir (empty if d2 is empty).
func medianXLDirFor(d2 string) string {
	if d2 == "" {
		return ""
	}
	return filepath.Join(d2, "median-xl")
}
