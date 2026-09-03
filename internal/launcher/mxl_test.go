package launcher

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Synthetic 40-char hex digests; the real values are verified during install.
const (
	fakeSHA1a = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	fakeSHA1b = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

const sampleManifest = `{
  "tag": "2.13.5",
  "location": "https://get.median-xl.com/get.php",
  "channel": "mxl_release",
  "files": [
    {"name": "d2gl.mpq", "url": "https://get.median-xl.com/get.php?type=mxl_release&tag=2.13.5&file=d2gl.mpq", "md5": "aaaa", "sha1": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "size": 65115716},
    {"name": "patch.mpq", "url": "https://get.median-xl.com/get.php?type=mxl_release&tag=2.13.5&file=patch.mpq", "md5": "cccc", "sha1": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "size": 12345}
  ]
}`

func TestParseManifest(t *testing.T) {
	m, err := parseManifest(strings.NewReader(sampleManifest))
	if err != nil {
		t.Fatalf("parseManifest: %v", err)
	}
	if m.Tag != "2.13.5" {
		t.Errorf("Tag = %q, want 2.13.5", m.Tag)
	}
	if m.Channel != "mxl_release" {
		t.Errorf("Channel = %q, want mxl_release", m.Channel)
	}
	if len(m.Files) != 2 {
		t.Fatalf("len(Files) = %d, want 2", len(m.Files))
	}
	d2gl := m.Files[0]
	if d2gl.Name != "d2gl.mpq" || d2gl.SHA1 != fakeSHA1a || d2gl.Size != 65115716 {
		t.Errorf("files[0] = %+v, want {d2gl.mpq %s 65115716}", d2gl, fakeSHA1a)
	}
	if d2gl.URL != "https://get.median-xl.com/get.php?type=mxl_release&tag=2.13.5&file=d2gl.mpq" {
		t.Errorf("files[0].URL = %q", d2gl.URL)
	}
	if m.Files[1].Name != "patch.mpq" || m.Files[1].Size != 12345 {
		t.Errorf("files[1] = %+v", m.Files[1])
	}
}

// sha1Hex builds a synthetic n-hex-character digest string for validation cases.
func sha1Hex(n int, c byte) string {
	return strings.Repeat(string(c), n)
}

func validFile(name string) ManifestFile {
	return ManifestFile{Name: name, SHA1: fakeSHA1a, Size: 100}
}

func TestValidateManifest(t *testing.T) {
	base := func() *Manifest {
		return &Manifest{Tag: "2.13.5", Channel: "mxl_release", Files: []ManifestFile{validFile("data.mpq")}}
	}

	tests := []struct {
		label string
		mut   func(m *Manifest)
	}{
		{"empty tag", func(m *Manifest) { m.Tag = "" }},
		{"tag with slash", func(m *Manifest) { m.Tag = "../etc" }},
		{"tag with space", func(m *Manifest) { m.Tag = "2.13 5" }},
		{"channel dotdot", func(m *Manifest) { m.Channel = ".." }},
		{"no files", func(m *Manifest) { m.Files = nil }},
		{"too many files", func(m *Manifest) {
			m.Files = make([]ManifestFile, maxManifestFiles+1)
			for i := range m.Files {
				m.Files[i] = validFile(fmt.Sprintf("f%d.mpq", i))
			}
		}},
		{"dup names", func(m *Manifest) {
			m.Files = []ManifestFile{validFile("a.mpq"), validFile("a.mpq")}
		}},
		{"negative size", func(m *Manifest) {
			m.Files = []ManifestFile{{Name: "a.mpq", SHA1: fakeSHA1a, Size: -1}}
		}},
		{"total size cap", func(m *Manifest) {
			m.Files = []ManifestFile{{Name: "a.mpq", SHA1: fakeSHA1a, Size: maxManifestBytes + 1}}
		}},
	}
	for _, tt := range tests {
		m := base()
		tt.mut(m)
		if err := m.Validate(); err == nil {
			t.Errorf("%s: Validate succeeded, want error", tt.label)
		}
	}

	for _, bad := range []string{
		"", "deadbeef", sha1Hex(39, 'a'), sha1Hex(41, 'a'), sha1Hex(40, 'g'),
	} {
		m := base()
		m.Files = []ManifestFile{{Name: "a.mpq", SHA1: bad, Size: 1}}
		if err := m.Validate(); err == nil {
			t.Errorf("sha1 %q: Validate succeeded, want error", bad)
		}
	}

	for _, name := range []string{
		"", "../evil", "..", ".", "sub/dir.mpq", `sub\dir.mpq`, "/abs.mpq",
		`C:\abs.mpq`, "C:abs.mpq", "a\x00b.mpq", strings.Repeat("x", 201),
	} {
		m := base()
		m.Files = []ManifestFile{{Name: name, SHA1: fakeSHA1a, Size: 1}}
		if err := m.Validate(); err == nil {
			t.Errorf("name %q: Validate succeeded, want error", name)
		}
	}

	// The happy path validates, and uppercase digests are normalized so the
	// later comparison against a lowercase hex encoding matches.
	m := base()
	m.Files = []ManifestFile{{Name: "UPPER.mpq", SHA1: strings.ToUpper(fakeSHA1b), Size: 1}}
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate ok manifest: %v", err)
	}
	if m.Files[0].SHA1 != fakeSHA1b {
		t.Errorf("uppercase sha1 not normalized: %q", m.Files[0].SHA1)
	}
}

func TestManifestURL(t *testing.T) {
	const base = "https://launcher.median-xl.com/mxl/release"
	tests := []struct {
		channel, want string
	}{
		{ChannelPublic, base + "/public/manifest"},
		{ChannelBeta, base + "/beta/manifest"},
		{"", base + "/public/manifest"},
		{"garbage", base + "/public/manifest"},
	}
	for _, tt := range tests {
		if got := manifestURL(tt.channel); got != tt.want {
			t.Errorf("manifestURL(%q) = %q, want %q", tt.channel, got, tt.want)
		}
	}
}

func TestFetchManifest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		_, _ = io.WriteString(w, sampleManifest)
	}))
	defer server.Close()

	m, err := fetchManifest(context.Background(), server.Client(), server.URL)
	if err != nil {
		t.Fatalf("fetchManifest: %v", err)
	}
	if m.Tag != "2.13.5" || len(m.Files) != 2 {
		t.Fatalf("manifest = %+v", m)
	}
}

func TestFetchManifestRejectsNonOKStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	if _, err := fetchManifest(context.Background(), server.Client(), server.URL); err == nil {
		t.Fatal("fetchManifest succeeded for a non-200 response")
	}
}

func TestFetchManifestRespectsCanceledContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := fetchManifest(ctx, server.Client(), server.URL); err == nil {
		t.Fatal("fetchManifest succeeded after the context was cancelled")
	}
}

func TestMirrorOrder(t *testing.T) {
	if got := mirrorOrder(""); len(got) != len(Mirrors) || got[0] != Mirrors[0] {
		t.Fatalf("mirrorOrder(\"\") = %v, want Mirrors in order", got)
	}
	if got := mirrorOrder("us2"); got[0] != "us2" || len(got) != len(Mirrors) {
		t.Fatalf("mirrorOrder(\"us2\") = %v, want us2 first then the rest", got)
	}
}

// SHA1("hello\n") = f572d396fae9206628714fb2ce00f72e94f2258f
func TestVerifySHA1(t *testing.T) {
	f, err := os.CreateTemp("", "mxl-verify-*")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString("hello\n"); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	const want = "f572d396fae9206628714fb2ce00f72e94f2258f"
	ok, err := VerifySHA1(f.Name(), want)
	if err != nil {
		t.Fatalf("VerifySHA1 correct: %v", err)
	}
	if !ok {
		t.Error("VerifySHA1 = false, want true for matching hash")
	}

	ok, err = VerifySHA1(f.Name(), "0000000000000000000000000000000000000000")
	if err != nil {
		t.Fatalf("VerifySHA1 wrong: %v", err)
	}
	if ok {
		t.Error("VerifySHA1 = true, want false for mismatched hash")
	}
}

// installMXL against a single fake mirror serving one file with a matching
// SHA1: the file lands in dir and the progress callback fires.
func TestInstallMXL(t *testing.T) {
	const payload = "mxl-payload"
	sum := sha1.Sum([]byte(payload))
	sha := hex.EncodeToString(sum[:])

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, payload)
	}))
	defer server.Close()

	m := &Manifest{Tag: "t", Channel: "ch", Files: []ManifestFile{{
		Name: "data.mpq", SHA1: sha, Size: int64(len(payload)),
	}}}
	dir := t.TempDir()

	var doneFiles int
	var totalFiles int
	var curFile string
	err := installMXL(context.Background(), server.Client(), dir, m,
		func(file string) []string { return []string{server.URL + "/" + file} },
		func(df, tf int, _, _ int64, name string) {
			doneFiles, totalFiles, curFile = df, tf, name
		})
	if err != nil {
		t.Fatalf("installMXL: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "data.mpq"))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != payload {
		t.Errorf("data.mpq = %q, want %q", got, payload)
	}
	if doneFiles != 1 || totalFiles != 1 || curFile != "data.mpq" {
		t.Errorf("progress = (%d,%d,%q), want (1,1,data.mpq)", doneFiles, totalFiles, curFile)
	}
}

// A SHA1 mismatch must remove the partial file so the next run re-downloads.
func TestInstallMXLRejectsSHA1Mismatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "bad")
	}))
	defer server.Close()

	m := &Manifest{Tag: "t", Channel: "ch", Files: []ManifestFile{{
		Name: "data.mpq", SHA1: sha1Hex(40, 'f'), Size: 3,
	}}}
	dir := t.TempDir()

	if err := installMXL(context.Background(), server.Client(), dir, m,
		func(file string) []string { return []string{server.URL + "/" + file} }, nil); err == nil {
		t.Fatal("installMXL succeeded for a SHA1 mismatch")
	}
	if _, err := os.Stat(filepath.Join(dir, "data.mpq")); !os.IsNotExist(err) {
		t.Fatalf("partial file left behind after mismatch: %v", err)
	}
}

// baseMPQ fixtures for CopyBaseMPQs: every name in baseMPQs present in the
// fake D2 folder, distinct payloads so partial copies are detectable.
func writeFakeD2(t *testing.T) (d2Dir, mxlDir string) {
	t.Helper()
	d2Dir, mxlDir = t.TempDir(), t.TempDir()
	for i, name := range baseMPQs {
		payload := fmt.Sprintf("payload-%s-%d", name, i)
		if err := os.WriteFile(filepath.Join(d2Dir, name), []byte(payload), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return d2Dir, mxlDir
}

// CopyBaseMPQs copies every base MPQ into the mod folder.
func TestCopyBaseMPQs(t *testing.T) {
	d2Dir, mxlDir := writeFakeD2(t)
	if err := CopyBaseMPQs(d2Dir, mxlDir); err != nil {
		t.Fatalf("CopyBaseMPQs: %v", err)
	}
	for i, name := range baseMPQs {
		got, err := os.ReadFile(filepath.Join(mxlDir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if want := fmt.Sprintf("payload-%s-%d", name, i); string(got) != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

// A truncated existing MPQ must be repaired: existence alone was trusted
// before, permanently preserving corruption across installs.
func TestCopyBaseMPQsRepairsTruncatedFile(t *testing.T) {
	d2Dir, mxlDir := writeFakeD2(t)
	if err := os.WriteFile(filepath.Join(mxlDir, "d2char.mpq"), []byte("short"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := CopyBaseMPQs(d2Dir, mxlDir); err != nil {
		t.Fatalf("CopyBaseMPQs: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(mxlDir, "d2char.mpq"))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := os.ReadFile(filepath.Join(d2Dir, "d2char.mpq"))
	if string(got) != string(want) {
		t.Errorf("d2char.mpq not repaired: got %d bytes, want %d", len(got), len(want))
	}
}

// A same-size existing MPQ is left alone (cheap idempotent re-runs).
func TestCopyBaseMPQsKeepsSameSizeFile(t *testing.T) {
	d2Dir, mxlDir := writeFakeD2(t)
	const marker = "x"
	// Same length as the real payload, different bytes.
	real, _ := os.ReadFile(filepath.Join(d2Dir, "d2char.mpq"))
	fake := strings.Repeat(marker, len(real))
	if err := os.WriteFile(filepath.Join(mxlDir, "d2char.mpq"), []byte(fake), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := CopyBaseMPQs(d2Dir, mxlDir); err != nil {
		t.Fatalf("CopyBaseMPQs: %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(mxlDir, "d2char.mpq"))
	if string(got) != fake {
		t.Error("same-size file was recopied, want skipped")
	}
}

// Missing source MPQs surface a wrapped error naming the file.
func TestCopyBaseMPQsReportsMissingSource(t *testing.T) {
	d2Dir, mxlDir := t.TempDir(), t.TempDir()
	err := CopyBaseMPQs(d2Dir, mxlDir)
	if err == nil || !strings.Contains(err.Error(), baseMPQs[0]) {
		t.Fatalf("CopyBaseMPQs missing source = %v, want error naming %s", err, baseMPQs[0])
	}
}

// A hostile manifest whose file name escapes the install directory must fail
// without writing anything outside dir.
func TestInstallMXLRejectsTraversalName(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "evil")
	}))
	defer server.Close()

	dir := t.TempDir()
	escaped := filepath.Join(filepath.Dir(dir), "pwned.txt")
	defer os.Remove(escaped)

	sum := sha1.Sum([]byte("evil"))
	m := &Manifest{Tag: "t", Channel: "ch", Files: []ManifestFile{{
		Name: "../pwned.txt", SHA1: hex.EncodeToString(sum[:]), Size: 4,
	}}}
	if err := installMXL(context.Background(), server.Client(), dir, m,
		func(file string) []string { return []string{server.URL + "/" + file} }, nil); err == nil {
		t.Fatal("installMXL accepted a manifest name outside the install dir")
	}
	if _, err := os.Stat(escaped); !os.IsNotExist(err) {
		t.Fatalf("traversal wrote %s: %v", escaped, err)
	}
}

// An unknown preferred mirror code falls back to the default order instead of
// flowing into mirror hostnames unchecked.
func TestMirrorOrderUnknownPreferredIsIgnored(t *testing.T) {
	got := mirrorOrder(`de2@evil.com`)
	if len(got) != len(Mirrors) || got[0] != Mirrors[0] {
		t.Fatalf("mirrorOrder(hostile input) = %v, want default order", got)
	}
}

// A corrupt download must leave any previous version of the file intact:
// the old implementation renamed the download into place first and deleted
// the destination after its hash check failed.
func TestInstallMXLKeepsPreviousFileOnCorruptDownload(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "truncated")
	}))
	defer server.Close()

	dir := t.TempDir()
	const prev = "previous-good-bytes"
	target := filepath.Join(dir, "data.mpq")
	if err := os.WriteFile(target, []byte(prev), 0o644); err != nil {
		t.Fatal(err)
	}

	sum := sha1.Sum([]byte("full-version"))
	m := &Manifest{Tag: "t", Channel: "ch", Files: []ManifestFile{{
		Name: "data.mpq", SHA1: hex.EncodeToString(sum[:]), Size: int64(len("full-version")),
	}}}
	if err := installMXL(context.Background(), server.Client(), dir, m,
		func(file string) []string { return []string{server.URL + "/" + file} }, nil); err == nil {
		t.Fatal("installMXL accepted a corrupt download")
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("previous file destroyed by failed download: %v", err)
	}
	if string(got) != prev {
		t.Fatalf("previous file corrupted: got %q", got)
	}
}

// A short (or oversized) download must be rejected before it replaces the
// destination, even when its SHA1 happens to match.
func TestInstallMXLRejectsWrongSize(t *testing.T) {
	const payload = "abc"
	sum := sha1.Sum([]byte(payload))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, payload)
	}))
	defer server.Close()

	dir := t.TempDir()
	m := &Manifest{Tag: "t", Channel: "ch", Files: []ManifestFile{{
		Name: "data.mpq", SHA1: hex.EncodeToString(sum[:]), Size: int64(len(payload)) + 10,
	}}}
	if err := installMXL(context.Background(), server.Client(), dir, m,
		func(file string) []string { return []string{server.URL + "/" + file} }, nil); err == nil {
		t.Fatal("installMXL accepted a short download")
	}
	if _, err := os.Stat(filepath.Join(dir, "data.mpq")); !os.IsNotExist(err) {
		t.Fatalf("short download installed: %v", err)
	}
}

// Cancelling the context mid-install aborts and surfaces ctx.Err().
func TestInstallMXLRespectsCanceledContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	m := &Manifest{Tag: "t", Channel: "ch", Files: []ManifestFile{{
		Name: "data.mpq", SHA1: fakeSHA1a, Size: 1,
	}}}
	if err := installMXL(ctx, server.Client(), t.TempDir(), m,
		func(file string) []string { return []string{server.URL + "/" + file} }, nil); err == nil {
		t.Fatal("installMXL succeeded after the context was cancelled")
	}
}
