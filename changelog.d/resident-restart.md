Fixed patch
- **Factory residents restart after they exit.** When the janitor or the
  scout agent exits to the shell, the orchestrator closes its tab and starts
  a new one. Before, it waited for the dead pane on every tick.
