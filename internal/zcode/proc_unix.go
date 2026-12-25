//go:build unix

package zcode

import (
	"os/exec"
	"syscall"
)

// ownGroup puts the server in its own process group, so killGroup also ends
// the helpers it spawned (they may hold its stdout open).
func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func killGroup(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
		_ = cmd.Process.Kill()
	}
}
