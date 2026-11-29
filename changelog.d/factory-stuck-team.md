Fixed patch
- **Factory closes a stuck team.** When a team gets 3 idle nudges with no new commit, the orchestrator closes the team and drops its claim, so the build slot is free for a new team. Set the limit with `FACTORY_TEAM_NUDGES`.
