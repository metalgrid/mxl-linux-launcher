package launcher

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// d2gl-mxl (https://github.com/GavinK88/d2gl-mxl-1.0) is the "unofficial
// graphics drivers" the official launcher offers: a newer glide wrapper +
// d2gl.mpq that adds HD fonts and an FPS boost. Installing backs up MXL's
// stock versions of the three files it touches and replaces them from the
// pinned release.

// d2glZipURL pins the driver download to the 1.0.5 release so every install
// is bit-identical. Upgrade by changing the URL and recomputing
// d2glZipSHA256 from the new asset.
const d2glZipURL = "https://github.com/GavinK88/d2gl-mxl-1.0/releases/download/1.0.5/Release.zip"

// d2glZipSHA256 is the SHA-256 of the pinned Release.zip asset
// (67406946 bytes, published at the release above). installD2GL refuses to
// extract a download with a different digest, so a tampered or silently
// re-uploaded asset fails closed.
const d2glZipSHA256 = "10a8c36b49db5cc9c9027f53f3a59f124ee3406041daeae5f38a74ab482e99ed"

// Download/extraction bounds. The real release is a few MB; these caps leave
// headroom while bounding a compromised or lying source. Vars so tests can
// exercise the boundaries cheaply.
var (
	d2glMaxZipBytes  int64 = 256 << 20
	d2glMaxFileBytes int64 = 200 << 20
)

// d2glCommitFault, when non-nil, is consulted before each file commits; it lets
// tests inject mid-commit failures to prove rollback. Production leaves it nil.
var d2glCommitFault func(name string) error

// d2glFiles are the three files the d2gl-mxl release replaces in the median-xl
// folder. The override must run after any MXL (re)install so it wins; see
// RestoreD2GL.
var d2glFiles = []string{"ddraw.dll", "glide3x.dll", "d2gl.mpq"}

func D2GLInstalled(mxlDir string) bool {
	if mxlDir == "" {
		return false
	}
	for _, f := range d2glFiles {
		if _, err := os.Stat(filepath.Join(mxlDir, f+".stock")); err != nil {
			return false
		}
	}
	return true
}

func InstallD2GL(ctx context.Context, mxlDir string, progress func(frac float32, label string)) error {
	return installD2GL(ctx, bodyHTTPClient, d2glZipURL, d2glZipSHA256, mxlDir, progress)
}

// installD2GL takes the HTTP client, URL, and expected digest so the download
// can run against a test server. The backup of the existing files is created
// only on first install, so re-installing to a newer d2gl-mxl preserves the
// original MXL stock files.
func installD2GL(ctx context.Context, client HTTPClient, url, wantSHA, mxlDir string, progress func(frac float32, label string)) error {
	if err := os.MkdirAll(mxlDir, 0o755); err != nil {
		return err
	}
	tmpName, err := downloadD2GLZip(ctx, client, url, wantSHA, progress)
	if err != nil {
		return err
	}
	defer os.Remove(tmpName)

	zr, err := zip.OpenReader(tmpName)
	if err != nil {
		return fmt.Errorf("d2gl zip open: %w", err)
	}
	defer zr.Close()
	matched, err := findWantedEntries(zr.File)
	if err != nil {
		return err
	}
	staged, err := stageAll(mxlDir, matched)
	defer removeStaged(staged)
	if err != nil {
		return fmt.Errorf("d2gl extract: %w", err)
	}
	if progress != nil {
		progress(1, "Installing d2gl-mxl…")
	}
	return commitStaged(mxlDir, staged)
}

// downloadD2GLZip streams the release zip into a temp file, hashing as it
// goes, bounded by d2glMaxZipBytes so a lying server cannot stream forever.
// The digest is checked against wantSHA before the temp path is returned, so
// callers never see an unverified archive. Returns the temp path; the caller
// owns cleanup.
func downloadD2GLZip(ctx context.Context, client HTTPClient, url, wantSHA string, progress func(frac float32, label string)) (string, error) {
	dctx, wd := armStallWatchdog(ctx)
	defer wd.stop()
	req, err := http.NewRequestWithContext(dctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("d2gl download: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("d2gl download: %s", resp.Status)
	}
	tmp, err := os.CreateTemp("", "d2gl-mxl-*.zip")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	succeeded := false
	defer func() {
		if !succeeded {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()

	total := resp.ContentLength
	hasher := sha256.New()
	var done int64
	buf := make([]byte, 1<<16)
	for {
		if ctx.Err() != nil {
			return "", context.Cause(dctx)
		}
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			done += int64(n)
			wd.kick()
			if done > d2glMaxZipBytes {
				return "", fmt.Errorf("d2gl download exceeds %d bytes", d2glMaxZipBytes)
			}
			if _, werr := tmp.Write(buf[:n]); werr != nil {
				return "", werr
			}
			if _, werr := hasher.Write(buf[:n]); werr != nil {
				return "", werr
			}
			if progress != nil && total > 0 {
				progress(float32(done)/float32(total), "Downloading d2gl-mxl…")
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return "", rerr
		}
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if got := hex.EncodeToString(hasher.Sum(nil)); got != wantSHA {
		return "", fmt.Errorf("d2gl download digest mismatch: got sha256 %s, want %s", got, wantSHA)
	}
	succeeded = true
	return tmpName, nil
}

// findWantedEntries maps each required filename to its single archive entry,
// matching by base name like the real release layout. A short archive aborts
// before anything is extracted or backed up; oversized entries are rejected on
// their declared size.
func findWantedEntries(files []*zip.File) (map[string]*zip.File, error) {
	matched := make(map[string]*zip.File, len(d2glFiles))
	for _, zf := range files {
		name := filepath.Base(zf.Name)
		if !wantedD2GLFiles[name] || zf.FileInfo().IsDir() {
			continue // unrelated entries never touch disk
		}
		if _, dup := matched[name]; dup {
			return nil, fmt.Errorf("d2gl zip has duplicate entry for %s", name)
		}
		if zf.UncompressedSize64 > uint64(d2glMaxFileBytes) {
			return nil, fmt.Errorf("d2gl zip entry %s is %d bytes (max %d)", name, zf.UncompressedSize64, d2glMaxFileBytes)
		}
		matched[name] = zf
	}
	var missing []string
	for _, f := range d2glFiles {
		if _, ok := matched[f]; !ok {
			missing = append(missing, f)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("d2gl zip is missing required files: %s", strings.Join(missing, ", "))
	}
	return matched, nil
}

// wantedD2GLFiles is the membership set behind findWantedEntries.
var wantedD2GLFiles = func() map[string]bool {
	m := make(map[string]bool, len(d2glFiles))
	for _, f := range d2glFiles {
		m[f] = true
	}
	return m
}()

// stageAll extracts every matched entry to same-directory temp files. Nothing
// in mxlDir is moved, overwritten, or backed up until commitStaged runs, so a
// staging failure leaves the mod folder exactly as it was. Callers clean up
// with removeStaged.
func stageAll(mxlDir string, matched map[string]*zip.File) (map[string]string, error) {
	staged := make(map[string]string, len(matched))
	for name, zf := range matched {
		tmp, err := os.CreateTemp(mxlDir, ".d2gl-stage-*")
		if err != nil {
			return staged, err
		}
		err = copyEntryBounded(zf, tmp)
		closeErr := tmp.Close()
		if err == nil {
			err = closeErr
		}
		if err == nil {
			staged[name] = tmp.Name()
			continue
		}
		os.Remove(tmp.Name())
		return staged, fmt.Errorf("extract %s: %w", name, err)
	}
	return staged, nil
}

// copyEntryBounded copies one zip entry into out, re-checking the size cap
// against actual bytes (the declared header is not trusted).
func copyEntryBounded(zf *zip.File, out *os.File) error {
	rc, err := zf.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	n, err := io.Copy(out, io.LimitReader(rc, d2glMaxFileBytes+1))
	if err != nil {
		return err
	}
	if n > d2glMaxFileBytes {
		return fmt.Errorf("entry %s expands past %d bytes", zf.Name, d2glMaxFileBytes)
	}
	return nil
}

func removeStaged(staged map[string]string) {
	for _, p := range staged {
		os.Remove(p) // no-op for committed files whose paths were renamed away
	}
}

// commitStaged swaps every staged file into place after preserving the current
// file as <name>.stock (first install only — later installs keep the original
// MXL stock backup). If any step fails partway, everything this run changed is
// rolled back: applied files are removed, backups restored, and the joined
// error returned.
func commitStaged(mxlDir string, staged map[string]string) error {
	var applied []string
	var backedUp []string
	rollback := func(cause error) error {
		var errs []error
		for _, f := range applied {
			if err := os.Remove(filepath.Join(mxlDir, f)); err != nil && !os.IsNotExist(err) {
				errs = append(errs, err)
			}
		}
		for i := len(backedUp) - 1; i >= 0; i-- {
			f := backedUp[i]
			if err := os.Rename(filepath.Join(mxlDir, f+".stock"), filepath.Join(mxlDir, f)); err != nil && !os.IsNotExist(err) {
				errs = append(errs, err)
			}
		}
		return fmt.Errorf("d2gl install failed (rolled back): %w", errors.Join(append([]error{cause}, errs...)...))
	}

	for _, f := range d2glFiles {
		if d2glCommitFault != nil {
			if err := d2glCommitFault(f); err != nil {
				return rollback(err)
			}
		}
		dst := filepath.Join(mxlDir, f)
		stock := dst + ".stock"
		if _, err := os.Stat(stock); err != nil {
			if _, err := os.Stat(dst); err == nil {
				if err := os.Rename(dst, stock); err != nil {
					return rollback(fmt.Errorf("backup %s: %w", f, err))
				}
				backedUp = append(backedUp, f)
			}
		}
		if err := os.Rename(staged[f], dst); err != nil {
			return rollback(fmt.Errorf("apply %s: %w", f, err))
		}
		applied = append(applied, f)
	}
	return nil
}

func RestoreD2GL(mxlDir string) error {
	for _, f := range d2glFiles {
		stock := filepath.Join(mxlDir, f+".stock")
		dst := filepath.Join(mxlDir, f)
		if _, err := os.Stat(stock); err != nil {
			continue
		}
		if err := os.Rename(stock, dst); err != nil {
			return fmt.Errorf("d2gl restore %s: %w", f, err)
		}
	}
	return nil
}
