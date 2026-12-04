//go:build !unix

package index

import "os/exec"

func runLow(cmd *exec.Cmd) error { return cmd.Run() }
