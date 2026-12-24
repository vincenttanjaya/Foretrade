//go:build unix

package llm

import (
	"os/exec"
	"syscall"
)

// ownGroup makes cmd the leader of a new process group, so killGroup reaches
// whatever it started and a Ctrl-C meant for Foretrade doesn't.
func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func killGroup(cmd *exec.Cmd) { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
