//go:build !windows

package signal

import (
	"syscall"
	"testing"
)

func TestClassifySignal(t *testing.T) {
	cases := []struct {
		name string
		sig  syscall.Signal
		want Action
	}{
		{"SIGTERM", syscall.SIGTERM, ActionShutdown},
		{"SIGINT", syscall.SIGINT, ActionShutdown},
		{"SIGQUIT", syscall.SIGQUIT, ActionShutdown},
		{"SIGUSR1", syscall.SIGUSR1, ActionReopenLogs},
		{"SIGUSR2", syscall.SIGUSR2, ActionStatusDump},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := ClassifySignal(test.sig); got != test.want {
				t.Fatalf("ClassifySignal(%s) = %d, want %d", test.name, got, test.want)
			}
		})
	}
}
