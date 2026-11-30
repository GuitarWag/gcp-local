Changed patch
- **Diff-size cap counts non-test lines.** The 1500-line diff cap in
  `scripts/ci/policy.sh` now excludes `tests/**` the way lockfiles are
  excluded, so a large feature whose non-test code fits the cap can land
  with its Go tests in one PR. The service-needs-tests rule still fails a
  PR that changes `internal/services/` without a test change. Closes #317.
