package durable

import (
	"os"
	"path/filepath"
	"testing"
)

// WriteFile into a folder that was just made, and again over the same name, then read it back. On Windows this is
// what failed with "Access is denied" when SyncDir flushed a directory.
func TestWriteFileNewFolderAndReplace(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "swarms", "erdos")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	for _, want := range []string{"first", "second, longer than the first"} {
		if err := WriteFile(path, []byte(want), 0o600); err != nil {
			t.Fatalf("WriteFile %q: %v", want, err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Fatalf("read %q, want %q", got, want)
		}
	}
	left, _ := filepath.Glob(filepath.Join(dir, ".config.json.tmp-*"))
	if len(left) != 0 {
		t.Fatalf("temporary files left behind: %v", left)
	}
}

func TestSyncDir(t *testing.T) {
	if err := SyncDir(t.TempDir()); err != nil {
		t.Fatalf("SyncDir on a folder: %v", err)
	}
	if err := SyncDir(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("SyncDir on a missing folder returned no error")
	}
}
