Fixed patch
- **Merged PRs unblock parked issues.** The blocked-issue pass removed the
  `factory:blocked` label only when the dependency named by the last
  `<!-- factory:blocked-by #N -->` comment had state CLOSED, so an issue
  parked on a pull request stayed blocked forever after that PR merged
  (#289 on #290). It now also unblocks on MERGED, and the orchestrator
  gains a `--selftest` mode that stubs `gh` and proves each case.
  Closes #368.
