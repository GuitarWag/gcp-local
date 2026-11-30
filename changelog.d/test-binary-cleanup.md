Fixed patch
- **Test harness: delete the built binaries.** The Go integration tests now
  delete the gcp-local and echofn binaries that they build when the run ends.
  The factory orchestrator also deletes the binaries of killed test runs
  after 3 hours. Before this change each run left about 130 MB in the temp
  folder, and the leftovers filled the disk.
