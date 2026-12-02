Fixed patch
- **Factory: a cancelled CI check no longer counts as a failure.** GitHub cancels a job when no runner is free, for example the macOS runner. `release.sh` closed release PRs and sent feature PRs back to fix for this. It now reruns the cancelled run and waits.
