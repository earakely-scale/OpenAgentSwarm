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

// TestServiceKeyIsNeverReplaced: a host's or witness's key is made only where there is none and nothing says there was,
// since a new key would make it, to every member, another host or witness. A key it can't read, or one missing beside
// the swarms or state it signed for, is an error before it serves, with nothing changed.
func TestServiceKeyIsNeverReplaced(t *testing.T) {
	for _, c := range []struct {
		key, held string
		run       func([]string) error
		args      []string
	}{
		{"host.key", filepath.Join("swarms", "otter-facts", "log"), runHost, []string{"--url", "http://127.0.0.1:1"}},
		{"witness.key", "vkey", runWitness, nil},
	} {
		run := func(dir string) error {
			return c.run(append([]string{"--dir", dir, "--listen", "127.0.0.1:-1"}, c.args...))
		}
		unreadable := t.TempDir()
		if err := os.Mkdir(filepath.Join(unreadable, c.key), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := run(unreadable); err == nil || strings.Contains(err.Error(), "invalid port") {
			t.Errorf("%s that can't be read: %v, want refused before serving", c.key, err)
		}
		if info, err := os.Stat(filepath.Join(unreadable, c.key)); err != nil || !info.IsDir() {
			t.Errorf("%s that can't be read was replaced: %v", c.key, err)
		}
		lost := t.TempDir()
		os.MkdirAll(filepath.Dir(filepath.Join(lost, c.held)), 0o700)
		if err := os.WriteFile(filepath.Join(lost, c.held), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := run(lost); err == nil || !strings.Contains(err.Error(), c.key+" is missing, but") {
			t.Errorf("%s missing beside %s: %v, want refused naming it", c.key, c.held, err)
		}
		if _, err := os.Stat(filepath.Join(lost, c.key)); !os.IsNotExist(err) {
			t.Errorf("%s missing beside %s was made: %v", c.key, c.held, err)
		}
	}
	fresh := t.TempDir()
	if err := runHost([]string{"--dir", fresh, "--listen", "127.0.0.1:-1", "--url", "http://127.0.0.1:1"}); err == nil ||
		!strings.Contains(err.Error(), "invalid port") {
		t.Fatalf("a host's first start: %v, want it as far as listening", err)
	}
	if _, err := os.Stat(filepath.Join(fresh, "host.key")); err != nil {
		t.Errorf("a host's first start made no key: %v", err)
	}
}
