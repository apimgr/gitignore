//go:build linux

package signal

import "testing"

func TestClassifySignalRTMIN3(t *testing.T) {
	if got := ClassifySignal(sigRTMIN3); got != ActionShutdown {
		t.Fatalf("ClassifySignal(SIGRTMIN+3) = %d, want %d", got, ActionShutdown)
	}
}
