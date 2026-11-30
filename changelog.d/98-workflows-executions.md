Added minor
- **Workflow executions and interpreter.** The emulator now executes
  workflows: an interpreter for the step subset (`assign`, `switch`,
  `for`, `return`, and the `http.get`/`http.post`/`http.call`
  connectors with `${...}` interpolation) runs each execution against
  the source revision pinned at create time. The
  `workflowexecutions.googleapis.com/v1` REST surface serves create,
  get, list and cancel with BASIC and FULL views. Runs are
  asynchronous: create returns an ACTIVE execution, and the first
  terminal write wins, so a racing cancel cannot corrupt the record.
  Deleting a workflow cancels its ACTIVE executions and removes their
  records, and /admin/reset clears the `workflows/executions`
  namespace. Closes #98.
