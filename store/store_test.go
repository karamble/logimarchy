package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteReplacesAndCreateRefusesToReplace(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "logimarchy"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.MkdirAll("backups/c08b"); err != nil {
		t.Fatal(err)
	}
	name := "backups/c08b/first.json"
	if err := d.Create(name, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The whole point of Create: a second backup under the same name must
	// fail, not replace the first.
	if err := d.Create(name, []byte("two"), 0o600); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("a second Create = %v, want it to refuse", err)
	}
	got, err := d.Read(name, 0o600)
	if err != nil || string(got) != "one" {
		t.Fatalf("got %q, %v", got, err)
	}
	if err := d.Write(name, []byte("three"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.Read(name, 0o600); string(got) != "three" {
		t.Errorf("Write did not replace: %q", got)
	}
	// No temporary file survives a successful write.
	entries, _ := os.ReadDir(filepath.Join(d.Path(), "backups/c08b"))
	if len(entries) != 1 {
		t.Errorf("left %d files behind", len(entries))
	}
}

func TestReadRefusesSymlinksAndOpenModes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logimarchy")
	d, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Write("config.json", []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Read("config.json", 0o600); !errors.Is(err, ErrTooOpen) {
		t.Errorf("a world-readable file was accepted: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(outside, []byte("x"), 0o600)
	os.Symlink(outside, filepath.Join(dir, "link"))
	if _, err := d.Read("link", 0o600); err == nil {
		t.Error("read through a symlink")
	}
	if err := d.Write("../escape", []byte("x"), 0o600); err == nil {
		t.Error("wrote outside the directory")
	}
}

func TestDefaultDirFollowsXDG(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/tmp/cfg")
	if got, _ := DefaultDir(); got != "/tmp/cfg/logimarchy" {
		t.Errorf("got %s", got)
	}
	// A relative XDG_CONFIG_HOME is invalid by the spec and ignored.
	t.Setenv("XDG_CONFIG_HOME", "rel")
	t.Setenv("HOME", "/home/x")
	if got, _ := DefaultDir(); got != "/home/x/.config/logimarchy" {
		t.Errorf("got %s", got)
	}
}
