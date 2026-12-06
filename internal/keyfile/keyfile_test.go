package keyfile

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestReadOrMake makes a key only where there is none and nothing says there was: a key it can't read, a link to a key
// that isn't there and a missing key beside what its owner keeps once it has one are errors, with nothing changed.
func TestReadOrMake(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "service", "agent.key")
	swarms := filepath.Join(dir, "service", "swarms")
	if err := os.MkdirAll(filepath.Join(swarms, ".import-tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	made, err := ReadOrMake(path, swarms)
	if err != nil {
		t.Fatalf("a folder holding only a temporary file kept a first key from being made: %v", err)
	}
	read, err := ReadOrMake(path, swarms)
	if err != nil || !bytes.Equal(made, read) {
		t.Fatalf("read back another key: %v", err)
	}
	seed, _ := os.ReadFile(path)

	unchanged := func(what string) {
		t.Helper()
		if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, seed) {
			t.Errorf("%s: the key changed or went: %v", what, err)
		}
	}
	os.WriteFile(path, []byte("not a seed"), 0o600)
	if _, err := ReadOrMake(path); err == nil || !strings.Contains(err.Error(), "is corrupt") {
		t.Errorf("a corrupt key: %v, want corrupt", err)
	}
	os.WriteFile(path, seed, 0o600)

	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		os.Chmod(path, 0)
		if _, err := ReadOrMake(path); err == nil || !os.IsPermission(err) {
			t.Errorf("a key it may not read: %v, want permission denied", err)
		}
		os.Chmod(path, 0o600)
		unchanged("a key it may not read")
	}
	asDir := filepath.Join(dir, "dir.key")
	os.Mkdir(asDir, 0o700)
	if _, err := ReadOrMake(asDir); err == nil {
		t.Error("a key that can't be read gave a key")
	}
	if info, err := os.Stat(asDir); err != nil || !info.IsDir() {
		t.Errorf("a key that can't be read was replaced: %v", err)
	}

	if runtime.GOOS != "windows" {
		link := filepath.Join(dir, "link.key")
		os.Symlink(filepath.Join(dir, "unmounted", "agent.key"), link)
		if _, err := ReadOrMake(link); err == nil || !strings.Contains(err.Error(), "which isn't there") {
			t.Errorf("a link to a key that isn't there: %v, want refused", err)
		}
		if _, err := os.Readlink(link); err != nil {
			t.Errorf("the link was replaced: %v", err)
		}
	}

	os.MkdirAll(filepath.Join(swarms, "otter-facts"), 0o700)
	os.Remove(path)
	if _, err := ReadOrMake(path, filepath.Join(dir, "service", "name"), swarms); err == nil ||
		!strings.Contains(err.Error(), "is missing, but "+swarms+" is there") {
		t.Errorf("a missing key beside the swarms it signed for: %v, want refused naming them", err)
	}
	os.WriteFile(filepath.Join(dir, "service", "name"), []byte("standby.example.net\n"), 0o600)
	os.RemoveAll(swarms)
	if _, err := ReadOrMake(path, filepath.Join(dir, "service", "name"), swarms); err == nil ||
		!strings.Contains(err.Error(), "name is there") {
		t.Errorf("a missing key beside the name it signed under: %v, want refused naming it", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("a refused key was made: %v", err)
	}
}
