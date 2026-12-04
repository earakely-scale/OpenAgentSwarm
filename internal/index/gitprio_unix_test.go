//go:build linux

package index

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

// TestGitRunsBelowTheHost has a child report its own niceness once it has been lowered. Linux only, where indexes
// run: CI's macOS runners start their processes at niceness -10 and keep a child there.
func TestGitRunsBelowTheHost(t *testing.T) {
	cmd := exec.Command("sh", "-c", "sleep 0.3; ps -o nice= -p $$")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := runLow(cmd); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != "10" {
		t.Fatalf("the child's niceness: %q", got)
	}
}
