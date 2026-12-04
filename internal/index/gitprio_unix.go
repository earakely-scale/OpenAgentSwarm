//go:build unix

package index

import (
	"os/exec"
	"syscall"
)

// runLow runs git below the host's priority: on a machine the index shares with a host, the index's reading gives way.
func runLow(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = syscall.Setpriority(syscall.PRIO_PROCESS, cmd.Process.Pid, gitNice)
	return cmd.Wait()
}
