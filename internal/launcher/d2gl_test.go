package launcher

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sha256hex is the hex SHA-256 of b, for wiring installD2GL's expected
// digest to whatever the test server serves.
func sha256hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// buildD2GLZip writes a zip whose entries have the three d2gl filenames at the
// root, so filepath.Base matches them like the real release.
func buildD2GLZip(t *testing.T, payload string) []byte {
	t.Helper()
	pr, pw := io.Pipe()
	go func() {
		zw := zip.NewWriter(pw)
		for _, name := range d2glFiles {
			w, err := zw.Create(name)
			if err != nil {
				_ = pw.CloseWithError(err)
				return
			}
			_, _ = io.WriteString(w, payload)
		}
		_ = zw.Close()
		_ = pw.Close()
	}()
	data, err := io.ReadAll(pr)
	if err != nil {
		t.Fatalf("read zip: %v", err)
	}
	return data
}

func TestInstallD2GL(t *testing.T) {
	const payload = "d2gl-bytes"
	zipBytes := buildD2GLZip(t, payload)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(zipBytes)
	}))
	defer server.Close()

	mxlDir := t.TempDir()
	// Pre-existing stock files should be backed up on first install.
	for _, f := range d2glFiles {
		if err := os.WriteFile(filepath.Join(mxlDir, f), []byte("stock"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	var lastFrac float32
	var lastLabel string
	if err := installD2GL(context.Background(), server.Client(), server.URL, sha256hex(zipBytes), mxlDir, func(frac float32, label string) {
		lastFrac, lastLabel = frac, label
	}); err != nil {
		t.Fatalf("installD2GL: %v", err)
	}

	if !D2GLInstalled(mxlDir) {
		t.Fatal("D2GLInstalled = false after install")
	}
	for _, f := range d2glFiles {
		got, err := os.ReadFile(filepath.Join(mxlDir, f))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		if string(got) != payload {
			t.Errorf("%s = %q, want %q", f, got, payload)
		}
		stock, err := os.ReadFile(filepath.Join(mxlDir, f+".stock"))
		if err != nil {
			t.Fatalf("read %s.stock: %v", f, err)
		}
		if string(stock) != "stock" {
			t.Errorf("%s.stock = %q, want stock (original not backed up)", f, stock)
		}
	}
	if lastFrac != 1 || lastLabel != "Installing d2gl-mxl…" {
		t.Errorf("final progress = (%v,%q), want (1, Installing)", lastFrac, lastLabel)
	}
}

func TestInstallD2GLRejectsNonOKStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusNotFound)
	}))
	defer server.Close()
	if err := installD2GL(context.Background(), server.Client(), server.URL, sha256hex(nil), t.TempDir(), nil); err == nil {
		t.Fatal("installD2GL succeeded for a 404")
	}
}

// A download whose digest does not match the pinned value is rejected before
// extraction: nothing is installed, nothing is backed up, existing files are
// untouched.
func TestInstallD2GLRejectsDigestMismatch(t *testing.T) {
	zipBytes := buildD2GLZip(t, "evil")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(zipBytes)
	}))
	defer server.Close()

	wrongSHA := sha256hex([]byte("not-the-payload"))
	if wrongSHA == sha256hex(zipBytes) {
		t.Fatal("test picked the correct digest by accident")
	}

	mxlDir := t.TempDir()
	for _, f := range d2glFiles {
		if err := os.WriteFile(filepath.Join(mxlDir, f), []byte("stock"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	err := installD2GL(context.Background(), server.Client(), server.URL, wrongSHA, mxlDir, nil)
	if err == nil {
		t.Fatal("installD2GL accepted a download with the wrong digest")
	}
	if !strings.Contains(err.Error(), "digest mismatch") {
		t.Errorf("error = %v, want a digest mismatch report", err)
	}
	got, rerr := os.ReadFile(filepath.Join(mxlDir, d2glFiles[0]))
	if rerr != nil || string(got) != "stock" {
		t.Errorf("%s modified by rejected download: %q, %v", d2glFiles[0], got, rerr)
	}
	if D2GLInstalled(mxlDir) {
		t.Error(".stock backups were created despite the digest mismatch")
	}
}

// An archive entry larger than the per-file cap is rejected before any
// destination is touched — no partial installs, no created .stock backups.
func TestInstallD2GLRejectsOversizedEntry(t *testing.T) {
	const payload = "z"
	zipBytes := buildD2GLZip(t, strings.Repeat(payload, 4096))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(zipBytes)
	}))
	defer server.Close()

	oldCap := d2glMaxFileBytes
	d2glMaxFileBytes = 1024
	defer func() { d2glMaxFileBytes = oldCap }()

	mxlDir := t.TempDir()
	for _, f := range d2glFiles {
		if err := os.WriteFile(filepath.Join(mxlDir, f), []byte("stock"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := installD2GL(context.Background(), server.Client(), server.URL, sha256hex(zipBytes), mxlDir, nil); err == nil {
		t.Fatal("installD2GL accepted an oversized zip entry")
	}
	if D2GLInstalled(mxlDir) {
		t.Error(".stock backups were created despite the rejected archive")
	}
}

// A release archive that is missing any required file aborts the install
// before mutating the mod folder.
func TestInstallD2GLRejectsIncompleteArchive(t *testing.T) {
	pr, pw := io.Pipe()
	go func() {
		zw := zip.NewWriter(pw)
		w, err := zw.Create(d2glFiles[0])
		if err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		_, _ = io.WriteString(w, "ddraw-bytes")
		_ = zw.Close()
		_ = pw.Close()
	}()
	zipBytes, err := io.ReadAll(pr)
	if err != nil {
		t.Fatalf("read zip: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(zipBytes)
	}))
	defer server.Close()

	mxlDir := t.TempDir()
	for _, f := range d2glFiles {
		if err := os.WriteFile(filepath.Join(mxlDir, f), []byte("stock"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := installD2GL(context.Background(), server.Client(), server.URL, sha256hex(zipBytes), mxlDir, nil); err == nil {
		t.Fatal("installD2GL accepted an incomplete archive")
	}
	got, err := os.ReadFile(filepath.Join(mxlDir, d2glFiles[0]))
	if err != nil || string(got) != "stock" {
		t.Errorf("%s modified by aborted install: %q, %v", d2glFiles[0], got, err)
	}
}

// A commit that fails partway must roll the whole install back: previously
// swapped files return to their originals and no half-installed state remains.
func TestInstallD2GLRollsBackOnFailedCommit(t *testing.T) {
	zipBytes := buildD2GLZip(t, "new")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(zipBytes)
	}))
	defer server.Close()

	mxlDir := t.TempDir()
	for _, f := range d2glFiles {
		if err := os.WriteFile(filepath.Join(mxlDir, f), []byte("old-"+f), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Fail when the LAST file commits, after the first two are swapped in.
	oldHook := d2glCommitFault
	d2glCommitFault = func(name string) error {
		if name == d2glFiles[len(d2glFiles)-1] {
			return errors.New("injected commit failure")
		}
		return nil
	}
	defer func() { d2glCommitFault = oldHook }()

	err := installD2GL(context.Background(), server.Client(), server.URL, sha256hex(zipBytes), mxlDir, nil)
	if err == nil {
		t.Fatal("installD2GL ignored the injected commit failure")
	}

	for _, f := range d2glFiles {
		got, rerr := os.ReadFile(filepath.Join(mxlDir, f))
		if rerr != nil {
			t.Fatalf("%s missing after rollback: %v", f, rerr)
		}
		if string(got) != "old-"+f {
			t.Errorf("%s = %q after rollback, want original %q", f, got, "old-"+f)
		}
		if _, serr := os.Stat(filepath.Join(mxlDir, f+".stock")); !os.IsNotExist(serr) {
			t.Errorf("%s.stock survived rollback: %v", f, serr)
		}
	}
	entries, _ := os.ReadDir(mxlDir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".d2gl-stage-") {
			t.Errorf("staging temp %s left behind", e.Name())
		}
	}
}
