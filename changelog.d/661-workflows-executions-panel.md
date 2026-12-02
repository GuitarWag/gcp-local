Added minor
- **Workflows console page shows executions.** The Workflows page gains an Executions panel for the selected workflow. It lists the workflow's executions newest-first with a state pill, id, startTime, endTime and duration, shows the truncated result on success and the error payload on failure, and refreshes on the same 3000 ms poll cadence as the rest of the page. Closes #661.
