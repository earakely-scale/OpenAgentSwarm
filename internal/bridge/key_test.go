package bridge

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestLoadKeyNeverReplacesAKey: a membership's key is made only in a folder that holds no membership yet. A key it may
// not read is an error, as is a missing key beside the membership's config; neither changes the folder.
func TestLoadKeyNeverReplacesAKey(t *testing.T) {
	dir := t.TempDir()
	made, err := LoadKey(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if read, err := LoadKey(dir, false); err != nil || !bytes.Equal(read, made) {
		t.Fatalf("read back another key: %v", err)
	}
	path := filepath.Join(dir, "agent.key")
	seed, _ := os.ReadFile(path)
	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		os.Chmod(path, 0)
		if _, err := LoadKey(dir, true); err == nil || !os.IsPermission(err) {
			t.Errorf("a key it may not read: %v, want permission denied", err)
		}
		os.Chmod(path, 0o600)
		if now, _ := os.ReadFile(path); !bytes.Equal(now, seed) {
			t.Error("a key it may not read was replaced")
		}
	}
	os.Remove(path)
	os.WriteFile(filepath.Join(dir, "config.json"), []byte("{}"), 0o600)
	if _, err := LoadKey(dir, true); err == nil || !strings.Contains(err.Error(), "agent.key is missing") {
		t.Errorf("a missing key beside the membership's config: %v, want refused", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("a refused load made a key: %v", err)
	}
}
