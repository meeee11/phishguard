//go:build windows

package cftunnel

import (
	"os/exec"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	tunnelJobOnce sync.Once
	tunnelJob     windows.Handle
)

func ensureTunnelJob() windows.Handle {
	tunnelJobOnce.Do(func() {
		job, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			return
		}
		var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
		if _, err := windows.SetInformationJobObject(
			job,
			windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)),
			uint32(unsafe.Sizeof(info)),
		); err != nil {
			_ = windows.CloseHandle(job)
			return
		}
		tunnelJob = job
	})
	return tunnelJob
}

func configureParentDeath(_ *exec.Cmd) {}

func attachParentDeath(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	job := ensureTunnelJob()
	if job == 0 {
		return
	}
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(proc)
	_ = windows.AssignProcessToJobObject(job, proc)
}
