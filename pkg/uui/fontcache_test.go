package uui

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

// TestFontExtractorExtractsAndCaches guards the on-demand .ttf extraction:
// the virtual asset path must be written into the temp dir with its real bytes,
// and a second request must reuse the same file (no re-write).
func TestFontExtractorExtractsAndCaches(t *testing.T) {
	const content = "fake-ttf-bytes"
	fsys := fstest.MapFS{
		"fonts/fake-display.otf": &fstest.MapFile{Data: []byte(content)},
	}
	ex, err := newFontExtractor(fsys)
	if err != nil {
		t.Fatalf("newFontExtractor: %v", err)
	}
	t.Cleanup(ex.close)

	p1, err := ex.path("fonts/fake-display.otf")
	if err != nil {
		t.Fatalf("path: %v", err)
	}
	if filepath.Base(p1) != "fake-display.otf" {
		t.Fatalf("extracted name = %q, want fake-display.otf", filepath.Base(p1))
	}
	if got, err := os.ReadFile(p1); err != nil || string(got) != content {
		t.Fatalf("extracted bytes = %q, %v; want %q", got, err, content)
	}

	// Second call must return the cached path.
	p2, err := ex.path("fonts/fake-display.otf")
	if err != nil {
		t.Fatalf("path (cached): %v", err)
	}
	if p2 != p1 {
		t.Fatalf("cached path = %q, want %q", p2, p1)
	}
}

// TestFontExtractorCloseRemovesTempDir guards shutdown cleanup: the extracted
// files and their temp dir must be gone after close (so the binary leaves no
// litter behind, matching App.Close).
func TestFontExtractorCloseRemovesTempDir(t *testing.T) {
	fsys := fstest.MapFS{
		"fonts/x.ttf": &fstest.MapFile{Data: []byte("x")},
	}
	ex, err := newFontExtractor(fsys)
	if err != nil {
		t.Fatalf("newFontExtractor: %v", err)
	}
	p, err := ex.path("fonts/x.ttf")
	if err != nil {
		t.Fatalf("path: %v", err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("extracted file should exist before close: %v", err)
	}
	dir := ex.dir
	ex.close()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("temp dir %s should be removed after close; stat err = %v", dir, err)
	}
}

// TestFontExtractorMissingAssetErrors guards the read path: a missing font must
// surface an error (which App.Font returns) rather than open an empty file.
func TestFontExtractorMissingAssetErrors(t *testing.T) {
	ex, err := newFontExtractor(fstest.MapFS{})
	if err != nil {
		t.Fatalf("newFontExtractor: %v", err)
	}
	t.Cleanup(ex.close)
	if _, err := ex.path("fonts/missing.ttf"); err == nil {
		t.Fatal("expected error for missing asset, got nil")
	}
}
