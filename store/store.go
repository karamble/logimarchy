// Package store reads and writes files in Logimarchy's own config directory,
// and nowhere else.
//
// Everything goes through an os.Root opened on that directory, so no name,
// however it is spelled, reaches outside it. Writes land in a temporary file
// that is synced and then renamed over the target, so a crash leaves either
// the old file or the new one, never half of either. Taken from the sibling
// plugin omagihu (store/store.go).
package store

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

// DefaultDir is ~/.config/logimarchy, or the same under XDG_CONFIG_HOME.
func DefaultDir() (string, error) {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" && filepath.IsAbs(x) {
		return filepath.Join(x, "logimarchy"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("finding the home directory: %w", err)
	}
	return filepath.Join(home, ".config", "logimarchy"), nil
}

// Dir is an open config directory.
type Dir struct {
	root *os.Root
	path string
}

// Open opens path, creating it 0700 when it is missing.
func Open(path string) (*Dir, error) {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return nil, fmt.Errorf("creating %s: %w", path, err)
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	return &Dir{root: root, path: path}, nil
}

// Path is the directory's path.
func (d *Dir) Path() string { return d.path }

// Close releases the directory.
func (d *Dir) Close() error { return d.root.Close() }

// ErrTooOpen means a file is readable by others than the user.
var ErrTooOpen = errors.New("file is readable by others")

// Read returns a file's contents. It refuses a symlink and a file whose mode
// allows more than want.
func (d *Dir) Read(name string, want fs.FileMode) ([]byte, error) {
	f, err := d.root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if perm := info.Mode().Perm(); perm&^want != 0 {
		return nil, fmt.Errorf("%s is mode %04o, want %04o: %w", filepath.Join(d.path, name), perm, want, ErrTooOpen)
	}
	return io.ReadAll(f)
}

// MkdirAll creates name and its parents inside the directory, 0700.
func (d *Dir) MkdirAll(name string) error {
	return d.root.MkdirAll(name, 0o700)
}

const tempPrefix = ".tmp-"

// Write replaces name with data, atomically.
func (d *Dir) Write(name string, data []byte, perm fs.FileMode) error {
	return d.write(name, data, perm, false)
}

// Create writes name with data and fails if name already exists, also
// atomically. Backups use it, so one can never replace another.
func (d *Dir) Create(name string, data []byte, perm fs.FileMode) error {
	return d.write(name, data, perm, true)
}

func (d *Dir) write(name string, data []byte, perm fs.FileMode, exclusive bool) (err error) {
	dir := filepath.Dir(name)
	tmp, err := tempName()
	if err != nil {
		return err
	}
	tmp = filepath.Join(dir, tmp)
	f, err := d.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return fmt.Errorf("creating a temporary file in %s: %w", d.path, err)
	}
	defer func() {
		if err != nil {
			_ = d.root.Remove(tmp)
		}
	}()
	if _, err = f.Write(data); err != nil {
		f.Close()
		return fmt.Errorf("writing %s: %w", tmp, err)
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return fmt.Errorf("syncing %s: %w", tmp, err)
	}
	if err = f.Close(); err != nil {
		return fmt.Errorf("closing %s: %w", tmp, err)
	}
	if exclusive {
		// A hard link fails when the target exists, which a rename would
		// silently replace.
		if err = d.root.Link(tmp, name); err != nil {
			return fmt.Errorf("creating %s: %w", name, err)
		}
		return d.root.Remove(tmp)
	}
	if err = d.root.Rename(tmp, name); err != nil {
		return fmt.Errorf("replacing %s: %w", name, err)
	}
	return nil
}

func tempName() (string, error) {
	b := make([]byte, 9)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("naming a temporary file: %w", err)
	}
	return tempPrefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// Exists reports whether name exists, without following a symlink.
func (d *Dir) Exists(name string) (bool, error) {
	_, err := d.root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// List returns the names of the files in dir, sorted. A missing dir has
// none.
func (d *Dir) List(dir string) ([]string, error) {
	f, err := d.root.Open(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() && !strings.HasPrefix(e.Name(), tempPrefix) {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

// Sweep removes temporary files a crash left at the top of the directory.
func (d *Dir) Sweep() (int, error) {
	dir, err := d.root.Open(".")
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), tempPrefix) {
			if d.root.Remove(e.Name()) == nil {
				removed++
			}
		}
	}
	return removed, nil
}
