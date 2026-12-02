Added minor
- **Offline console fonts.** The console now works with no network. Roboto, Roboto Mono and the Material Symbols icons the console uses are embedded in the binary and served from /console/static/fonts/ instead of being requested from Google Fonts. Sidebar icons and text render offline, on a plane or in CI. Closes #665.
