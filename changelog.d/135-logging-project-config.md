Added minor
- **Logging project-scope config surface.** The logging service now serves
  the project-scope config surface on `/v2/projects/{p}/...`: logs list and
  delete, sink CRUD, metric CRUD and exclusion CRUD. `Client.Logs` and
  `DeleteLog` and the sink, metric and exclusion clients in the Go SDK
  work against the emulator; the Python and TypeScript suites land in
  #160. Closes #135.
