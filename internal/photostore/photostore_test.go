package photostore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestValidName(t *testing.T) {
	valid := []string{"a.jpg", "photo-1-1797336474623324968.png", "IMG 0001.JPG", "a..b.jpg", "über.jpg"}
	for _, name := range valid {
		if !ValidName(name) {
			t.Errorf("ValidName(%q) = false, want true", name)
		}
	}
	invalid := []string{
		"", ".", "..", ".hidden", ".thumbs",
		"../a.jpg", "a/b.jpg", "/etc/passwd", `..\a.jpg`, `a\b.jpg`,
		"a\x00.jpg", "a\n.jpg", "a\x7f.jpg",
	}
	for _, name := range invalid {
		if ValidName(name) {
			t.Errorf("ValidName(%q) = true, want false", name)
		}
	}
}

func TestRemoveStaysInsideTheDirectory(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "photos")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "secret")
	if err := os.WriteFile(outside, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"../secret", outside, "..", "", "sub/../../secret"} {
		if err := Remove(dir, name); !errors.Is(err, ErrInvalidName) {
			t.Errorf("Remove(%q) error = %v, want ErrInvalidName", name, err)
		}
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("a file outside the directory was removed: %v", err)
	}

	// A link is removed itself; what it points to stays.
	if err := os.Symlink(outside, filepath.Join(dir, "link.jpg")); err != nil {
		t.Fatal(err)
	}
	if err := Remove(dir, "link.jpg"); err != nil {
		t.Fatalf("Remove(link): %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "link.jpg")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the link was not removed (stat error = %v)", err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("the link's target was removed: %v", err)
	}
}

func TestRemove(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.jpg"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := Remove(dir, "a.jpg"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.jpg")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a.jpg still exists (stat error = %v)", err)
	}
	// Removing what is already gone is not an error.
	if err := Remove(dir, "a.jpg"); err != nil {
		t.Errorf("Remove of a missing file: %v", err)
	}
	if err := Remove(filepath.Join(dir, "missing-dir"), "a.jpg"); err != nil {
		t.Errorf("Remove in a missing directory: %v", err)
	}
}
