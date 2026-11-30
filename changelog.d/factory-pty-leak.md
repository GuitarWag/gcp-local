Fixed patch
- **Factory: stop a leaking opencode-pty daemon.** The orchestrator now
  stops an idle `opencode-pty` daemon that holds more than
  `FACTORY_PTY_PIPES` (default 1000) open pipes. The daemon leaks the pipes
  of finished shells and used more than 1 GB after one day.
