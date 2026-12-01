Added minor
- **HelpHive support-bot scenario test.** The tests now include an
  end-to-end scenario for a fictional help-desk company: a ticket
  round-trip through Firestore, the Gemini fixture (generate, stream and
  count tokens, with one injected 429 and a retry) and a structured
  Logging entry read back through the generated REST client. The
  emulator also accepts the enum-int severity form the official logging
  REST client sends. Closes #461.
