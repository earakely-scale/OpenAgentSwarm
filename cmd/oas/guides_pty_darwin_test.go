//go:build darwin

package main

import (
	"context"
	"os"
	"os/exec"
)

// runAtTerminal runs argv at a terminal, through script(1), as a person's shell would, and returns what it printed there.
// Its input stays open until it ends, so script sends it no end of input.
func runAtTerminal(ctx context.Context, env []string, dir string, argv []string) (string, error) {
	cmd := exec.CommandContext(ctx, "script", append([]string{"-q", "/dev/null"}, argv...)...)
	cmd.Env, cmd.Dir = env, dir
	in, keep, err := os.Pipe()
	if err != nil {
		return "", err
	}
	defer in.Close()
	defer keep.Close()
	cmd.Stdin = in
	out, err := cmd.CombinedOutput()
	return string(out), err
}
