package relay

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestRelayNeverReplacesItsKey: the relay's key is what every receipt it signs is checked by, so it makes one only on
// its first start. A key it may not read, such as one restored as root, is an error, as is a missing key beside the
// name and mailboxes it signed for; neither changes the folder.
func TestRelayNeverReplacesItsKey(t *testing.T) {
	dir := t.TempDir()
	r, err := Open(dir, "relay.example.net", "http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	vkey := r.signer.VKey
	path := filepath.Join(dir, "relay.key")
	seed, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := Open(dir, "", "http://127.0.0.1:1"); err != nil || r.signer.VKey != vkey {
		t.Fatalf("a restart read another key: %v", err)
	}
	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		os.Chmod(path, 0)
		if _, err := Open(dir, "", "http://127.0.0.1:1"); err == nil || !os.IsPermission(err) {
			t.Errorf("a key it may not read: %v, want permission denied", err)
		}
		os.Chmod(path, 0o600)
		if now, _ := os.ReadFile(path); !bytes.Equal(now, seed) {
			t.Error("a key it may not read was replaced")
		}
	}
	os.Remove(path)
	if _, err := Open(dir, "", "http://127.0.0.1:1"); err == nil || !strings.Contains(err.Error(), "relay.key is missing") {
		t.Errorf("a missing key beside the relay's name: %v, want refused", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("a refused start made a key: %v", err)
	}
}
