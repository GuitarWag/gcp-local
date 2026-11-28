Changed patch
- **Factory second PRs and resident passes.** A team that needs a second
  PR files an issue for it and parks its own issue with `factory:blocked`
  until that issue closes. The orchestrator sends `RUN PASS` again when a
  resident does not start its pass.
