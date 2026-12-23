//go:build !linux && !windows

package cftunnel

import "os/exec"

func configureParentDeath(_ *exec.Cmd) {}
func attachParentDeath(_ *exec.Cmd)    {}
