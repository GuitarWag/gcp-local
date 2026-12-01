Added minor
- **Service Usage console page.** A `/console/serviceusage` page with the
  19-service catalog, a status pill per row and one-click enable/disable,
  backed by the three console endpoints (list, enable, disable). The
  console reads and writes the same store records as the REST surface, so
  the console and `/v1/projects/*/services` agree on the stored state.
  Closes #398.
