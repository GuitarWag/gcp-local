Added minor
- **`gcp-local start --no-daemon --exit-with-parent`.** The emulator stops when the process that started it exits, also after `kill -9`. The Go, Python and TypeScript test harnesses use the flag, so a stopped test run no longer leaves emulators behind. Before this change, factory agents left about 12 emulators every 5 minutes.
