//go:build linux

package cftunnel

import (
	"os/exec"
	"syscall"
)

func configureParentDeath(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Pdeathsig = syscall.SIGTERM
}

func attachParentDeath(_ *exec.Cmd) {}
