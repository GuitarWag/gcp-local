Added minor
- **CI recipe job.** A new ci-recipe workflow runs the README CI recipe
  on ubuntu and macOS against the commit under test: it installs gcp-local
  from the checkout, starts the emulator with the recipe's commands, and
  runs the tests/ci-recipe scenario tests with the recipe's env vars.
  Closes #405.
