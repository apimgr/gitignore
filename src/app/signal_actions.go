package app

import (
	"log"
	"runtime"
)

func reopenLogs() {
	if err := reopenApplicationLogs(); err != nil {
		log.Printf("SIGUSR1: failed to reopen log files: %v", err)
		return
	}
	log.Println("SIGUSR1: log files reopened")
}

func dumpStatus() {
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	log.Printf("SIGUSR2 status dump: goroutines=%d alloc=%dKiB sys=%dKiB numgc=%d",
		runtime.NumGoroutine(), memory.Alloc/1024, memory.Sys/1024, memory.NumGC)
}
