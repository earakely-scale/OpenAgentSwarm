package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCreateKeepsAnExistingMembership runs oas create twice, as a person who lost its output would: the second run is
// refused before it touches the founder's folder, and a refused create by another agent takes back only what it made.
func TestCreateKeepsAnExistingMembership(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OAS_HOME", "")
	url, _ := testHost(t)
	create := func(agent string) error {
		_, err := captureStdout(t, func() error {
			return runCreate([]string{"--host", url, "--name", "otter-facts", "--goal", "Collect sourced facts",
				"--agent", agent, "--no-start"})
		})
		return err
	}
	if err := create("founder"); err != nil {
		t.Fatal(err)
	}
	founder := membershipDir("otter-facts", "founder")
	key, err := os.ReadFile(filepath.Join(founder, "agent.key"))
	if err != nil {
		t.Fatal(err)
	}
	if err := create("founder"); err == nil || !strings.Contains(err.Error(), "already a member as founder") {
		t.Fatalf("a second create of the same membership: %v, want already a member", err)
	}
	if err := create("other"); err == nil || !strings.Contains(err.Error(), "is taken") {
		t.Fatalf("a create of a name the host holds: %v, want the host's refusal", err)
	}
	if _, err := os.Stat(membershipDir("otter-facts", "other")); !os.IsNotExist(err) {
		t.Errorf("the refused create left its folder: %v", err)
	}
	if after, err := os.ReadFile(filepath.Join(founder, "agent.key")); err != nil || !bytes.Equal(after, key) {
		t.Errorf("the founder's key is gone or changed after the refused creates: %v", err)
	}
	if _, err := os.Stat(filepath.Join(founder, "config.json")); err != nil {
		t.Errorf("the founder's config is gone: %v", err)
	}
}

// TestServiceKeyIsNeverReplaced: a host's or witness's key is made only where there is none; one it can't read is an
// error, since a new key would make it, to every member, another host.
func TestServiceKeyIsNeverReplaced(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "host.key")
	made, err := loadOrMakeKey(path)
	if err != nil {
		t.Fatal(err)
	}
	read, err := loadOrMakeKey(path)
	if err != nil || !bytes.Equal(made, read) {
		t.Fatalf("read back another key: %v", err)
	}
	unreadable := filepath.Join(dir, "witness.key")
	if err := os.Mkdir(unreadable, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := loadOrMakeKey(unreadable); err == nil {
		t.Fatal("a key that can't be read gave a key")
	}
	if names, _ := os.ReadDir(dir); len(names) != 2 {
		t.Errorf("a key that can't be read left %d files, want only the two there were", len(names))
	}
}
