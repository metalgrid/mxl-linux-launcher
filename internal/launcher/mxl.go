// Package launcher fetches, verifies, and installs the ~80 Median XL mod files
// (~600 MB) straight into the install folder. Each manifest file ships its own
// URL + SHA1 + size, so there is no archive to extract — just per-file
// download-then-rename with a SHA1 gate.
package launcher

import (
	"cmp"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Mod release channels on the MXL CDN. "public" is the stable channel;
// "beta" is the opt-in preview (e.g. BETA-2.14.8). Both manifests are public
// URLs — enrollment is purely a client-side choice, mirroring the official
// launcher's "Install beta" checkbox.
const (
	ChannelPublic = "public"
	ChannelBeta   = "beta"
)

// manifestBaseURL is the launcher API root; manifests live at
// /mxl/release/{channel}/manifest. Unknown channel values fall back to the
// stable channel so a corrupt config can't break updates.
const manifestBaseURL = "https://launcher.median-xl.com/mxl/release"

func manifestURL(channel string) string {
	if channel != ChannelBeta {
		channel = ChannelPublic
	}
	return manifestBaseURL + "/" + channel + "/manifest"
}

// Mirrors is the set of known-good Cloudflare-fronted mirror subdomains.
var Mirrors = []string{"de2", "us1", "us2", "us3", "cz"}

type ManifestFile struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	MD5  string `json:"md5"`
	SHA1 string `json:"sha1"`
	Size int64  `json:"size"`
}

type Manifest struct {
	Tag      string         `json:"tag"`
	Location string         `json:"location"`
	Channel  string         `json:"channel"`
	Files    []ManifestFile `json:"files"`
}

// Manifest content limits: the public manifest lists ~80 files (~600 MB), so
// these caps leave generous headroom while bounding a hostile response.
// Vars so tests can exercise the boundaries cheaply.
var (
	maxManifestFiles       = 512
	maxManifestBytes int64 = 8 << 30 // 8 GiB total download volume
)

// Validate rejects manifests that could abuse the installer: tags or channels
// that are not safe URL/path segments, file names that would escape the
// install directory (path traversal via filepath.Join), malformed digests,
// negative sizes, duplicate names, and implausible file counts or volumes.
// SHA1 values are normalized to lowercase because VerifySHA1 compares against
// hex.EncodeToString output. Call it before using any other field.
func (m *Manifest) Validate() error {
	if !safeSegment(m.Tag) {
		return fmt.Errorf("mxl: manifest tag %q is not a safe path segment", m.Tag)
	}
	if !safeSegment(m.Channel) {
		return fmt.Errorf("mxl: manifest channel %q is not a safe path segment", m.Channel)
	}
	if len(m.Files) == 0 {
		return fmt.Errorf("mxl: manifest lists no files")
	}
	if len(m.Files) > maxManifestFiles {
		return fmt.Errorf("mxl: manifest lists %d files (max %d)", len(m.Files), maxManifestFiles)
	}
	seen := make(map[string]struct{}, len(m.Files))
	var total int64
	for i := range m.Files {
		f := &m.Files[i]
		if !safeManifestName(f.Name) {
			return fmt.Errorf("mxl: unsafe manifest file name %q", f.Name)
		}
		if _, dup := seen[f.Name]; dup {
			return fmt.Errorf("mxl: duplicate manifest file name %q", f.Name)
		}
		seen[f.Name] = struct{}{}
		if !isSHA1Hex(f.SHA1) {
			return fmt.Errorf("mxl: file %s has invalid sha1 %q", f.Name, f.SHA1)
		}
		f.SHA1 = strings.ToLower(f.SHA1)
		if f.Size < 0 {
			return fmt.Errorf("mxl: file %s has negative size %d", f.Name, f.Size)
		}
		total += f.Size
	}
	if total > maxManifestBytes {
		return fmt.Errorf("mxl: manifest totals %d bytes (max %d)", total, maxManifestBytes)
	}
	return nil
}

// safeSegment reports whether s is a short [A-Za-z0-9._-] token, fit for both
// a URL path component and a filesystem path component as-is.
func safeSegment(s string) bool {
	if s == "" || len(s) > 64 || s == "." || s == ".." {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

// safeManifestName reports whether name is a flat relative file name whose join
// with any directory stays inside it. It rejects empty/oversized names, NUL,
// both slash flavours and colons (Windows drive forms), absolute paths, and
// anything containing a separator under either OS's rules, so a hostile
// manifest cannot traverse out of the install directory.
func safeManifestName(name string) bool {
	const maxNameLen = 200
	switch {
	case name == "" || len(name) > maxNameLen:
		return false
	case strings.ContainsAny(name, `/\:`):
		return false
	case strings.ContainsRune(name, 0):
		return false
	case name == "." || name == "..":
		return false
	case filepath.IsAbs(name) || filepath.Base(name) != name || path.Base(name) != name:
		return false
	}
	return true
}

// isSHA1Hex reports whether s is exactly 40 hexadecimal characters.
func isSHA1Hex(s string) bool {
	if len(s) != 40 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
		default:
			return false
		}
	}
	return true
}

func FetchManifest(ctx context.Context, channel string) (*Manifest, error) {
	return fetchManifestBounded(ctx, metaHTTPClient, manifestURL(channel), manifestTimeout)
}

// fetchManifestBounded fetches and validates a manifest under a total deadline.
// The process context outlives the app, so without this bound a stalled server
// would hang the fetch until shutdown.
func fetchManifestBounded(ctx context.Context, client HTTPClient, url string, total time.Duration) (*Manifest, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, total,
		fmt.Errorf("manifest fetch exceeded %s", total))
	defer cancel()
	return fetchManifest(ctx, client, url)
}

func fetchManifest(ctx context.Context, client HTTPClient, url string) (*Manifest, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("manifest: %s", resp.Status)
	}
	m, err := parseManifest(resp.Body)
	if err != nil {
		return nil, err
	}
	// The manifest steers downloads; validate it at the network boundary too.
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return m, nil
}

func parseManifest(r io.Reader) (*Manifest, error) {
	var m Manifest
	if err := json.NewDecoder(r).Decode(&m); err != nil {
		return nil, err
	}
	return &m, nil
}

// VerifySHA1 computes the SHA1 of the file at path (hex-encoded lowercase) and
// reports whether it equals want.
func VerifySHA1(path, want string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	h := sha1.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == want, nil
}

func mirrorOrder(preferred string) []string {
	if !validMirrorCode(preferred) {
		return Mirrors
	}
	out := []string{preferred}
	for _, m := range Mirrors {
		if m != preferred {
			out = append(out, m)
		}
	}
	return out
}

// validMirrorCode reports whether s is a plain mirror token ("de2", "us1").
// Anything else — including hostile strings with '@' or '/' that could reshape
// a mirror hostname — falls back to the default order.
func validMirrorCode(s string) bool {
	if len(s) < 2 || len(s) > 16 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-':
		default:
			return false
		}
	}
	return true
}

func mirrorURL(mirror, channel, tag, file string) string {
	u := url.URL{
		Scheme: "https",
		Host:   mirror + "-get.median-xl.com",
		Path:   path.Join("/", channel, tag, file),
	}
	return u.String()
}

func InstallMXL(ctx context.Context, dir string, m *Manifest, preferredMirror string, progress func(doneFiles, totalFiles int, doneBytes, totalBytes int64, curFile string)) error {
	order := mirrorOrder(preferredMirror)
	urlsFor := func(file string) []string {
		out := make([]string, len(order))
		for i, mir := range order {
			out[i] = mirrorURL(mir, m.Channel, m.Tag, file)
		}
		return out
	}
	return installMXL(ctx, bodyHTTPClient, dir, m, urlsFor, progress)
}

// installMXL takes the HTTP client and a per-file URL resolver so the download
// path is testable without the network. progress (if non-nil) is called after
// each file with running totals.
func installMXL(ctx context.Context, client HTTPClient, dir string, m *Manifest, urlsFor func(file string) []string, progress func(doneFiles, totalFiles int, doneBytes, totalBytes int64, curFile string)) error {
	// Defense in depth: FetchManifest validates too, but installMXL is also
	// called directly (tests) and is the operation that trusts every Name.
	if err := m.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	totalFiles := len(m.Files)
	var totalBytes int64
	for _, f := range m.Files {
		totalBytes += f.Size
	}

	var doneFiles int
	var doneBytes int64
	report := func(name string, size int64) {
		doneFiles++
		doneBytes += size
		if progress != nil {
			progress(doneFiles, totalFiles, doneBytes, totalBytes, name)
		}
	}

	for _, f := range m.Files {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		target := filepath.Join(dir, f.Name)
		if ok, _ := pathExists(target); ok {
			if verified, _ := VerifySHA1(target, f.SHA1); verified {
				report(f.Name, f.Size)
				continue
			}
		}
		// downloadTo verifies size and digest before anything replaces target,
		// so a corrupt download cannot destroy the file it would replace.
		if err := downloadTo(ctx, client, urlsFor(f.Name), target, f.SHA1, f.Size); err != nil {
			return err
		}
		report(f.Name, f.Size)
	}
	return nil
}

func pathExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}

// baseMPQs are the Diablo II game-data MPQs that MXL's Game.exe expects to find
// in its own folder. The MXL manifest ships only the mod's own files; these
// come from the base install. patch_d2.mpq is excluded — MXL ships its own —
// and bncache.dat is runtime-generated, so neither is copied.
var baseMPQs = []string{
	"d2char.mpq", "d2data.mpq", "d2exp.mpq", "d2music.mpq", "d2sfx.mpq",
	"d2speech.mpq", "d2video.mpq", "d2xmusic.mpq", "d2xtalk.mpq", "d2xvideo.mpq",
}

func CopyBaseMPQs(d2Dir, mxlDir string) error {
	for _, name := range baseMPQs {
		srcPath := filepath.Join(d2Dir, name)
		srcInfo, err := os.Stat(srcPath)
		if err != nil {
			return fmt.Errorf("copy %s: %w", name, err)
		}
		dst := filepath.Join(mxlDir, name)
		if dstInfo, statErr := os.Stat(dst); statErr == nil && dstInfo.Size() == srcInfo.Size() {
			continue // same-size copy already present; size is checked because a
			// truncated leftover must be repaired, not trusted.
		}
		if err := copyFileAtomic(srcPath, dst, srcInfo.Size()); err != nil {
			return fmt.Errorf("copy %s: %w", name, err)
		}
	}
	return nil
}

// copyFileAtomic copies src to a temp file beside dst, requires the copy to be
// complete (byte count == wantSize), and only then renames it over dst — so a
// cancelled or failed copy can never leave a truncated MPQ at the final path.
func copyFileAtomic(src, dst string, wantSize int64) (rerr error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(dst), ".mxl-mpq-*")
	if err != nil {
		return err
	}
	tmpName := out.Name()
	defer func() {
		if rerr != nil {
			_ = os.Remove(tmpName)
		}
	}()
	copied, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	err = cmp.Or(copyErr, closeErr)
	var shortErr error
	if err == nil && copied != wantSize {
		shortErr = fmt.Errorf("copied %d bytes, want %d", copied, wantSize)
	}
	if err = cmp.Or(err, shortErr); err != nil {
		return err
	}
	return os.Rename(tmpName, dst)
}

func downloadTo(ctx context.Context, client HTTPClient, candidates []string, target, wantSHA1 string, wantSize int64) error {
	var lastErr error
	for _, url := range candidates {
		err := downloadOne(ctx, client, url, target, wantSHA1, wantSize)
		if err == nil {
			return nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return ctx.Err() // don't hammer the remaining mirrors on cancel
		}
	}
	return fmt.Errorf("all mirrors failed for %s: %w", filepath.Base(target), lastErr)
}

// downloadOne streams url into a temp file in target's directory and renames it
// into place only after the byte count matches wantSize (when non-negative;
// validated manifests always set it) and the SHA1 matches wantSHA1. Until that
// verification passes, an existing target is never touched. On any failure the
// temp file is removed.
func downloadOne(ctx context.Context, client HTTPClient, url, target, wantSHA1 string, wantSize int64) (retErr error) {
	dctx, wd := armStallWatchdog(ctx)
	defer wd.stop() // cancel(nil): no effect unless the watchdog fired first
	req, err := http.NewRequestWithContext(dctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", url, resp.Status)
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".mxl-dl-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		if retErr != nil {
			tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()

	// Hash while copying, bound total size at wantSize, and kick the stall
	// watchdog per chunk so a silent connection errors instead of hanging.
	h := sha1.New()
	buf := make([]byte, 64<<10)
	var n int64
	for {
		nr, rerr := resp.Body.Read(buf)
		if nr > 0 {
			n += int64(nr)
			if n > wantSize {
				return fmt.Errorf("download %s: got more than %d bytes", url, wantSize)
			}
			h.Write(buf[:nr])
			if _, werr := tmp.Write(buf[:nr]); werr != nil {
				return werr
			}
			wd.kick()
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if n != wantSize {
		return fmt.Errorf("download %s: got %d bytes, want %d", url, n, wantSize)
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), wantSHA1) {
		return fmt.Errorf("download %s: sha1 mismatch", url)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, target)
}
