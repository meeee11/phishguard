//go:build windows

package util

import (
	"os"
	"strings"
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
	procSetConsoleOutputCP       = kernel32.NewProc("SetConsoleOutputCP")
	procSetConsoleCP             = kernel32.NewProc("SetConsoleCP")
	procSetConsoleTitleW         = kernel32.NewProc("SetConsoleTitleW")
)

const (
	enableVirtualTerminalProcessing = 0x0004
	ctrlCloseEvent                  = 0x2
	cpUTF8                          = 65001
)

func OwnsConsole() bool {
	hwnd, _, _ := procGetConsoleWindow.Call()
	if hwnd == 0 {
		return false
	}
	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid == uint32(os.Getpid())
}

func HideOwnConsole() {
	if OwnsConsole() {
		procFreeConsole.Call()
	}
}

func EnableANSIColors() {
	procSetConsoleOutputCP.Call(cpUTF8)
	procSetConsoleCP.Call(cpUTF8)
	for _, f := range []*os.File{os.Stdout, os.Stderr} {
		var mode uint32
		h := f.Fd()
		if r, _, _ := procGetConsoleMode.Call(h, uintptr(unsafe.Pointer(&mode))); r != 0 {
			procSetConsoleMode.Call(h, uintptr(mode|enableVirtualTerminalProcessing))
		}
	}
}

func SupportsANSI(f *os.File) bool {
	if f == nil || os.Getenv("NO_COLOR") != "" || strings.EqualFold(os.Getenv("TERM"), "dumb") {
		return false
	}
	var mode uint32
	r, _, _ := procGetConsoleMode.Call(f.Fd(), uintptr(unsafe.Pointer(&mode)))
	return r != 0 && (mode&enableVirtualTerminalProcessing) != 0
}

func SetConsoleTitle(title string) {
	if title == "" {
		return
	}
	if ptr, err := syscall.UTF16PtrFromString(title); err == nil {
		procSetConsoleTitleW.Call(uintptr(unsafe.Pointer(ptr)))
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
