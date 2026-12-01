//go:build !windows

package cursor

import (
	"os/exec"
	"syscall"
)

// killProcessGroup runs the CLI in its own process group and, on
// cancellation, ends the whole group: cursor-agent is a shell script that
// starts node, and killing only the script would leave node running.
func killProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
