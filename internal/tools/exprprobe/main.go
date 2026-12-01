// Package main drives the workflows expression engine for the tests/go suite.
// tests/go is a separate Go module and cannot import internal packages, so
// the engine is reached through this binary.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/GuitarWag/gcp-local/internal/services/workflows"
)

type probeRequest struct {
	Mode string         `json:"mode"`
	Src  string         `json:"src"`
	Vars map[string]any `json:"vars"`
}

func exitBad(msg string) {
	fmt.Fprint(os.Stderr, "error: "+msg+"\n")
	os.Exit(1)
}

func main() {
	var req probeRequest
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		exitBad(err.Error())
	}
	var result any
	var err error
	switch req.Mode {
	case "expr":
		result, err = workflows.Evaluate(req.Src, req.Vars)
	case "str":
		result, err = workflows.EvalString(req.Src, req.Vars)
	default:
		exitBad("unknown mode: " + req.Mode)
	}
	if err != nil {
		fmt.Fprint(os.Stderr, "error: "+err.Error()+"\n")
		os.Exit(2)
	}
	_ = json.NewEncoder(os.Stdout).Encode(result)
}
