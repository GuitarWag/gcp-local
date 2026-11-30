Fixed patch
- **Test harness readiness window.** The Go test harness now waits up to
  30s for the emulator to report ready, up from 10s. `TestDashboardStateAPI`
  flaked once under `-race -shuffle=on` load because the emulator missed
  the old window; it passed standalone and on rerun. The poll interval
  stays at 50ms, so the normal path is unchanged.
