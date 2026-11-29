Fixed patch
- **Factory survives a GitHub outage.** The orchestrator runs each tick in a subshell, and a failed label count counts as 0. A GitHub 504 on 2026-11-29 gave an empty count, the arithmetic failed, and the orchestrator stopped for 7 hours.
