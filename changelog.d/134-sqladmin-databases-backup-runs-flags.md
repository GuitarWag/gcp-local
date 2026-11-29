Added minor
- **Cloud SQL Admin API.** The cloudsql service serves the sqladmin v1beta4
  REST surface: databases CRUD, backupRuns (newest first, paginated), a static
  flags table filtered by databaseVersion, and operations.get that reports
  DONE immediately for polling. Closes #134.
