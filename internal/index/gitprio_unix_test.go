//go:build unix

package index

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

// TestGitRunsBelowTheHost has a child report its own niceness once it has been lowered.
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
