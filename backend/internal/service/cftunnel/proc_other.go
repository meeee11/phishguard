//go:build !linux

package cftunnel

import "os/exec"

func configureParentDeath(_ *exec.Cmd) {}
