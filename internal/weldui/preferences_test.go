package weldui

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRestoreDriver(t *testing.T) {
	dir := t.TempDir()
	names := []string{"ddraw.dll", "glide3x.dll", "d2gl.mpq"}
	for _, name := range names {
		for suffix, contents := range map[string]string{"": "driver", ".stock": "stock"} {
			if err := os.WriteFile(filepath.Join(dir, name+suffix), []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := restoreDriver(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(data) != "stock" {
			t.Fatalf("%s: %q, %v", name, data, err)
		}
		if _, err := os.Stat(filepath.Join(dir, name+".stock")); !os.IsNotExist(err) {
			t.Fatalf("stock backup remains: %v", err)
		}
	}
}

func TestRestoreDriverRefusesIncompleteBackups(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ddraw.dll")
	if err := os.WriteFile(path, []byte("driver"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := restoreDriver(dir); err == nil {
		t.Fatal("accepted incomplete backups")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "driver" {
		t.Fatalf("driver changed: %q, %v", data, err)
	}
}
