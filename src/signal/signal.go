package signal

import "os"

// Action identifies the application work required after an operating-system signal.
type Action uint8

const (
	ActionShutdown Action = iota
	ActionReopenLogs
	ActionStatusDump
)

// NotifyShutdownSignals subscribes ch to the platform signals handled by the application.
func NotifyShutdownSignals(ch chan<- os.Signal) {
	notifyShutdownSignals(ch)
}

// ClassifySignal maps a received signal to its application action.
func ClassifySignal(sig os.Signal) Action {
	return classifySignal(sig)
}
