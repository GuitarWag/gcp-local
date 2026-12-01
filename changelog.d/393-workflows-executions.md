Added minor
- **Workflows executions.** The emulator now runs workflow executions:
  it evaluates the workflow source (assign, switch, for, call:
  http.get/post/call, return) against the argument and serves
  create/get/list/cancel on workflowexecutions.googleapis.com/v1.
  Executions run to SUCCEEDED/FAILED/CANCELLED with error payloads,
  BASIC/FULL views, and a delete cascade that cancels and removes a
  workflow's records when the workflow is deleted.
