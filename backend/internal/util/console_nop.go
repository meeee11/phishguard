//go:build !windows

package util

import (
	"os"
	"os/signal"
	"strings"
	"syscall"
)

func OwnsConsole() bool        { return false }
func HideOwnConsole()          {}
func EnableANSIColors()        {}
func SetConsoleTitle(_ string) {}

func SupportsANSI(f *os.File) bool {
	if f == nil || os.Getenv("NO_COLOR") != "" || strings.EqualFold(os.Getenv("TERM"), "dumb") {
		return false
	}
	fi, err := f.Stat()
	return err == nil && (fi.Mode()&os.ModeCharDevice) != 0
}

func SurviveConsoleClose(onDetach func()) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGHUP)
	go func() {
		for range ch {
			if onDetach != nil {
				onDetach()
			}
		}
	}()
}
