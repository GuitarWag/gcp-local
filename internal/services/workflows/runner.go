package workflows

// startExecutionRunner launches the background goroutine that evaluates the
// workflow source snapshot captured at create time. The source and the
// argument are pinned in the closure so a patch never affects a running or
// finished execution. The runner writes the terminal record under the
// service mutex; a cancel or delete that races the write is a no-op.
func (s *Service) startExecutionRunner(exe Execution, source string) {
	go func() {
		result, err := runWorkflow(source, exe.Argument, s.client)
		if err == nil {
			s.writeTerminal(exe.Name, stateSucceeded, result, nil)
			return
		}
		s.writeTerminal(exe.Name, stateFailed, nil, &ExecutionError{Payload: errorPayload(err)})
	}()
}

// stopRunners is the daemon shutdown drain: it cancels every ACTIVE
// execution via the shared first-terminal-write-wins path. In-flight runner
// goroutines finish their current evaluation and no-op at their terminal
// write because the record is no longer ACTIVE. Wave 3 wires it into the
// Service's Stop().
func (s *Service) stopRunners() {
	all, err := s.store.List(NamespaceExecutions, "projects/")
	if err != nil {
		return
	}
	for key := range all {
		s.writeTerminal(key, stateCancelled, nil, &ExecutionError{Payload: cancelPayload()})
	}
}
