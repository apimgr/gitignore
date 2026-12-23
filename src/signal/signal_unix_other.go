//go:build !windows && !linux

package signal

import "os"

func notifyPlatformSignals(chan<- os.Signal) {}
