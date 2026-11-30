Fixed patch
- **TypeScript test harness: delete the built binary.** The vitest global
  teardown now deletes the gcp-local binary that the setup builds (about
  43 MB per run). The factory sweep of old test binaries now also matches
  the folder names that Node.js makes.
