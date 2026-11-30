package main

import (
	"context"
	"os"
	"time"
)

// watchParent stops the emulator when the process that started it exits.
// macOS has no parent-death signal, so poll the parent PID.
func watchParent(ctx context.Context, cancel context.CancelFunc) {
	ppid := os.Getppid()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if os.Getppid() != ppid {
				flushCoverage()
				cancel()
				return
			}
		}
	}
}
