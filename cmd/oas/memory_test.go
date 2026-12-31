package main

import "testing"

func TestMemoryLocalOnly(t *testing.T) {
	t.Setenv("OAS_HOME", t.TempDir())
	t.Setenv("CLAUDECODE", "")
	t.Setenv("OAS_AGENT_SESSION", "1")
	if err := runMemory([]string{"search"}); err == nil {
		t.Fatal("agent session saw drafts")
	}
	t.Setenv("OAS_AGENT_SESSION", "")
	if err := runMemory([]string{"search"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add"}, {"verify"}, {"verify", "../bad"}, {"unknown"}} {
		if err := runMemory(args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}
