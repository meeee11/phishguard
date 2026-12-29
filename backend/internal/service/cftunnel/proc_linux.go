//go:build linux

package cftunnel

import (
	"os/exec"
	"syscall"
)

// configureParentDeath isolates cloudflared in its own process group rather than
// setting Linux Pdeathsig (which fires prematurely when the spawning Go OS thread exits).
func configureParentDeath(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

func attachParentDeath(_ *exec.Cmd) {}
