Added minor
- **Logging project-scope config surface.** The logging service now serves
  the project-scope config surface on `/v2/projects/{p}/...`: logs list and
  delete, sink CRUD, metric CRUD and exclusion CRUD. `Client.Logs` and
  `DeleteLog`, sink, metric and exclusion clients in the Go, Python and
  TypeScript SDKs work against the emulator. Closes #135.
