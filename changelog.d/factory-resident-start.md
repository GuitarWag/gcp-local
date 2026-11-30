Fixed patch
- **Factory: a new resident is not closed at start.** The orchestrator
  sent "RUN PASS" in the same tick that opened a new janitor or scout tab.
  At that time the agent did not run yet, so the orchestrator took the tab
  as exited and closed it, and it opened a new tab every tick. Now the
  orchestrator sends the first pass one tick later.
