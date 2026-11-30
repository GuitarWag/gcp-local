Added minor
- **Cloud Build emulator.** `cloudbuild.googleapis.com` v1 builds CRUD and
  build triggers over REST, on global and regional paths, with a timed
  `QUEUED -> WORKING -> SUCCESS` lifecycle and longrunning operation views
  over builds. Builds never run containers. Closes #67.
