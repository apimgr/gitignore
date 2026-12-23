//go:build !windows

package signal

import (
	"os"
	"os/signal"
	"syscall"
)

func notifyShutdownSignals(ch chan<- os.Signal) {
	signal.Notify(ch,
		syscall.SIGTERM,
		syscall.SIGINT,
		syscall.SIGQUIT,
		syscall.SIGUSR1,
		syscall.SIGUSR2,
	)
	notifyPlatformSignals(ch)
	signal.Ignore(syscall.SIGHUP)
}

func classifySignal(sig os.Signal) Action {
	switch sig {
	case syscall.SIGUSR1:
		return ActionReopenLogs
	case syscall.SIGUSR2:
		return ActionStatusDump
	default:
		return ActionShutdown
	}
}
