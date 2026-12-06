package standby

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestStandbyNeverReplacesItsKey: the swarms that name a standby name its key, so it makes one only before it has a
// name or a copy of a swarm. A key it may not read, such as one restored as root, is an error, as is a missing key
// beside its name or its copies; neither changes the folder.
func TestStandbyNeverReplacesItsKey(t *testing.T) {
	dir := t.TempDir()
	open := func() (*Standby, error) {
		return Open(dir, "standby.example.net", "http://127.0.0.1:1", "http://127.0.0.1:1", 0)
	}
	s, err := open()
	if err != nil {
		t.Fatal(err)
	}
	vkey := s.Info().VKey
	path := filepath.Join(dir, "agent.key")
	seed, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if s, err := open(); err != nil || s.Info().VKey != vkey {
		t.Fatalf("a restart read another key: %v", err)
	}
	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		os.Chmod(path, 0)
		if _, err := open(); err == nil || !os.IsPermission(err) {
			t.Errorf("serve with a key it may not read: %v, want permission denied", err)
		}
		if _, err := Add(context.Background(), dir, "http://127.0.0.1:1/s/otter-facts"); err == nil ||
			!os.IsPermission(err) {
			t.Errorf("add with a key it may not read: %v, want permission denied", err)
		}
		os.Chmod(path, 0o600)
		if now, _ := os.ReadFile(path); !bytes.Equal(now, seed) {
			t.Error("a key it may not read was replaced")
		}
	}
	os.Remove(path)
	if _, err := open(); err == nil || !strings.Contains(err.Error(), "agent.key is missing") {
		t.Errorf("serve with its key missing beside its name: %v, want refused", err)
	}
	os.Remove(filepath.Join(dir, "standby.json"))
	os.MkdirAll(filepath.Join(dir, "swarms", "oas1otters"), 0o700)
	if _, err := Add(context.Background(), dir, "http://127.0.0.1:1/s/otter-facts"); err == nil ||
		!strings.Contains(err.Error(), "agent.key is missing") {
		t.Errorf("add with its key missing beside a copy it keeps: %v, want refused", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("a refused start made a key: %v", err)
	}
}
