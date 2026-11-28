Added minor
- **Cloud SQL Admin API.** The cloudsql service now serves the sqladmin
  v1beta4 REST surface: databases, backupRuns and flags, plus
  operations.get for polling. Real Google Cloud SDK clients in Go,
  Python and TypeScript can run database and backup workflows against
  the emulator. Databases support full CRUD, with update replacing
  charset and collation and patch merging only the fields the body
  carries. Backup runs are stored as records, listed newest first, and
  support pagination with maxResults and pageToken. A static flags
  table filters by the databaseVersion query parameter. Operations are
  DONE immediately, so clients can poll them after any mutation.
Closes #134.
