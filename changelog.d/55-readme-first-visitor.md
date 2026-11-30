Changed patch
- **A friendlier README for first-time visitors.** The README fixes the
  stale install download URL, and adds a Quickstart section, a table of
  contents and a requirements line. The fake credentials file now carries a
  real RSA key and a token URI that points at the emulator's own `/token`
  endpoint, so SDK clients authenticate without contacting Google. Closes #55.
