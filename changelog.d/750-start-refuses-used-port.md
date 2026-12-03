Fixed patch

- **`gcp-local start` refuses an occupied port.** Daemon-mode start used to
  report success whenever anything answered `/healthz` on the target port,
  even when the freshly spawned child had died on a bind conflict — so a
  stale emulator from an earlier run silently kept serving old code and a
  rebuild-plus-restart appeared to work. Start now fails with
  "port N already in use" before spawning, surfaces the child's stderr,
  and no longer mistakes another process's readiness for its own.
