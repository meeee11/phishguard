//go:build windows

package util

import (
	"os"
	"syscall"
	"unsafe"
)

var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	user32                       = syscall.NewLazyDLL("user32.dll")
	procGetConsoleWindow         = kernel32.NewProc("GetConsoleWindow")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procFreeConsole              = kernel32.NewProc("FreeConsole")
	procGetConsoleMode           = kernel32.NewProc("GetConsoleMode")
	procSetConsoleMode           = kernel32.NewProc("SetConsoleMode")
	procSetConsoleCtrlHandler    = kernel32.NewProc("SetConsoleCtrlHandler")
)

const (
	enableVirtualTerminalProcessing = 0x0004
	ctrlCloseEvent                  = 0x2
)

func HideOwnConsole() {
	hwnd, _, _ := procGetConsoleWindow.Call()
	if hwnd == 0 {
		return
	}
	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == uint32(os.Getpid()) {
		procFreeConsole.Call()
	}
}

func EnableANSIColors() {
	for _, f := range []*os.File{os.Stdout, os.Stderr} {
		var mode uint32
		h := f.Fd()
		if r, _, _ := procGetConsoleMode.Call(h, uintptr(unsafe.Pointer(&mode))); r != 0 {
			procSetConsoleMode.Call(h, uintptr(mode|enableVirtualTerminalProcessing))
		}
	}
}

func SurviveConsoleClose(onDetach func()) {
	if hwnd, _, _ := procGetConsoleWindow.Call(); hwnd == 0 {
		return
	}
	cb := syscall.NewCallback(func(event uint32) uintptr {
		if event != ctrlCloseEvent {
			return 0
		}
		if onDetach != nil {
			onDetach()
		}
		procFreeConsole.Call()
		return 1
	})
	procSetConsoleCtrlHandler.Call(cb, 1)
}
