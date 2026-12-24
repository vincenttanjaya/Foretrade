//go:build !unix

package llm

import "os/exec"

// ponytail: no process groups on Windows, so only Codex itself is killed; a job object if it ever starts children there.
func ownGroup(*exec.Cmd) {}

func killGroup(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
