//go:build !windows

package updater

import (
	"fmt"
	"io"
	"os"
	"syscall"
	"time"
)

func replaceBinaryAtomic(stagedPath, exePath string) error {
	mode := os.FileMode(0o755)
	if info, err := os.Stat(exePath); err == nil {
		mode = info.Mode() | 0o111
	}
	if err := os.Chmod(stagedPath, mode); err != nil {
		return fmt.Errorf("chmod staged binary: %w", err)
	}
	// Best-effort backup copy for manual rollback.
	_ = copyFile(exePath, exePath+".old", mode)
	if err := os.Rename(stagedPath, exePath); err != nil {
		return fmt.Errorf("atomic rename executable: %w", err)
	}
	return nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// WaitForProcessExit waits up to timeout for pid to exit.
func WaitForProcessExit(pid int, timeout time.Duration) {
	if pid <= 0 || pid == os.Getpid() {
		return
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// SpawnReplacement replaces the current process image in-place using execve
// (same PID, ideal under systemd/daemons and direct CLI runs alike).
func SpawnReplacement(exePath string, origArgs []string) error {
	argv := append([]string{exePath}, StripWaitPIDArg(origArgs)...)
	return syscall.Exec(exePath, argv, os.Environ())
}
