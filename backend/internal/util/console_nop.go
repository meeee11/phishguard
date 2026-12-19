//go:build !windows

package util

import (
	"os"
	"os/signal"
	"syscall"
)

func HideOwnConsole()   {}
func EnableANSIColors() {}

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
