//go:build windows

package updater

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

func replaceBinaryAtomic(stagedPath, exePath string) error {
	backupPath := exePath + ".old"
	if err := os.Remove(backupPath); err != nil && !os.IsNotExist(err) {
		// If a previous .old file is still locked by AV/indexers, move it aside.
		_ = os.Rename(backupPath, fmt.Sprintf("%s.%d", backupPath, time.Now().Unix()))
	}
	if err := os.Rename(exePath, backupPath); err != nil {
		return fmt.Errorf("move current executable aside: %w", err)
	}
	if err := os.Rename(stagedPath, exePath); err != nil {
		// Roll back so the original binary stays at exePath.
		_ = os.Rename(backupPath, exePath)
		return fmt.Errorf("activate new executable: %w", err)
	}
	return nil
}

// WaitForProcessExit waits up to timeout for pid to terminate (used by the
// newly spawned binary after a self-update so port/DB locks are fully released).
func WaitForProcessExit(pid int, timeout time.Duration) {
	if pid <= 0 || pid == os.Getpid() {
		return
	}
	const synchronize = 0x00100000
	h, err := syscall.OpenProcess(synchronize, false, uint32(pid))
	if err != nil {
		return
	}
	defer syscall.CloseHandle(h)
	ms := uint32(timeout / time.Millisecond)
	_, _ = syscall.WaitForSingleObject(h, ms)
}

// SpawnReplacement starts the updated executable with the same CLI args plus
// -wait-pid=<currentPid> so it cleanly takes over once this process exits.
func SpawnReplacement(exePath string, origArgs []string) error {
	// Prepend -wait-pid before original args so Go's flag.Parse always sees it
	// even if origArgs contains positional arguments or a "--" terminator.
	args := append([]string{"-wait-pid", strconv.Itoa(os.Getpid())}, StripWaitPIDArg(origArgs)...)
	cmd := exec.Command(exePath, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = os.Environ()
	return cmd.Start()
}
