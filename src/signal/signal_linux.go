//go:build linux

package signal

import (
	"os"
	"os/signal"
	"syscall"
)

const sigRTMIN3 = syscall.Signal(37)

func notifyPlatformSignals(ch chan<- os.Signal) {
	signal.Notify(ch, sigRTMIN3)
}
