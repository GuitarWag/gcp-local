// Test fixture for the Cloud Run jobs tests. One binary covers three modes
// via its first argument:
//
//	success	  exit 0 immediately
//	failure   exit 1, after printing to stderr
//	long-running  sleep 30s then exit 0 (for the cancel test)
package main

import (
	"fmt"
	"os"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: jobsfixture <success|failure|long-running>")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "success":
		os.Exit(0)
	case "failure":
		fmt.Fprintln(os.Stderr, "jobsfixture: failure mode")
		os.Exit(1)
	case "long-running":
		time.Sleep(30 * time.Second)
		os.Exit(0)
	default:
		fmt.Fprintf(os.Stderr, "unknown mode %q\n", os.Args[1])
		os.Exit(2)
	}
}
