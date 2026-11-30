Fixed patch
- **Factory: close a stuck resident.** When the janitor or the scout works
  on one pass for `FACTORY_RESIDENT_MAX_MIN` minutes (default 90), the
  orchestrator closes it and starts a new one. Before this change a model
  outage kept the janitor busy for hours, and no cleanup ran.
