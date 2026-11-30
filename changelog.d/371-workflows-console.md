Added minor
- **Workflows console page.** The console now renders a Workflows page: every workflow lists with state, revisionId, description and callLogLevel, the detail pane shows the full sourceContents, and one-click delete removes a workflow. Console APIs back the page at `/console/api/workflows/workflows` (list) and `/console/api/workflows/workflow` (detail and delete). Closes #371.
