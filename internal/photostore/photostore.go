// Package photostore holds the rules for files kept in the photos directory:
// which names are acceptable there, and how a file is removed without ever
// leaving that directory.
package photostore

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ErrInvalidName is returned for a name that cannot be a file directly inside
// the photos directory.
var ErrInvalidName = errors.New("invalid photo file name")

// ValidName reports whether name is a bare file name that may live directly in
// the photos directory. Path separators, traversal components, control
// characters and dot-files (the thumbnail cache and temporary files) are
// refused.
func ValidName(name string) bool {
	if name == "" || strings.HasPrefix(name, ".") {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return false
		}
	}
	return name == filepath.Base(name)
}

// Remove deletes the named file from dir. The name must pass ValidName and the
// operation is confined to dir by the operating system, so a stored value can
// never reach a file outside the photos directory. A missing file is not an
// error.
func Remove(dir, name string) error {
	if !ValidName(name) {
		return ErrInvalidName
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	defer root.Close()
	if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
