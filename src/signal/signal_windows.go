//go:build windows

package signal

import (
	"os"
	"os/signal"
)

func notifyShutdownSignals(ch chan<- os.Signal) {
	signal.Notify(ch, os.Interrupt)
}

func classifySignal(os.Signal) Action {
	return ActionShutdown
}
