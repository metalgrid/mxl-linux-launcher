package assets

import (
	"io/fs"
	"testing"
)

// runtimeAssets lists every asset the launcher loads at runtime; FS must embed
// all of them. Guards the //go:embed directive against a typo that would
// silently drop an asset (the launcher would then fail only at first use).
func TestFSContainsAllRuntimeAssets(t *testing.T) {
	fsys := FS()
	for _, name := range []string{
		"background.png",
		"logo.gif",
		"icon.ico",
		"icon.png",
		"fonts/RobotoCondensed.ttf",
		"fonts/fa-solid-900.ttf",
		"fonts/fa-brands-400.ttf",
		"fonts/metamorphous.otf",
		"cursors/d2r-pointing-hand.png",
		"cursors/d2r-clicking-hand.png",
		"ui/button.webp",
		"ui/settings-button.png",
		"ui/scroll-icon.png",
	} {
		info, err := fs.Stat(fsys, name)
		if err != nil {
			t.Errorf("embedded asset missing: %s: %v", name, err)
			continue
		}
		if info.Size() == 0 {
			t.Errorf("embedded asset empty: %s", name)
		}
	}
}

// TestOpenReadsRealBytes opens the background and checks the PNG signature, so a
// broken embed (e.g. placeholder/empty data) is caught here, not at render time.
func TestOpenReadsRealBytes(t *testing.T) {
	f, err := Open("background.png")
	if err != nil {
		t.Fatalf("Open(background.png): %v", err)
	}
	defer f.Close()

	sig := make([]byte, 8) // PNG signature: 0x89 P N G \r \n 0x1a \n
	if _, err := f.Read(sig); err != nil {
		t.Fatalf("read background.png: %v", err)
	}
	want := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	if string(sig) != string(want) {
		t.Fatalf("background.png signature = % x, want PNG signature", sig)
	}
}
