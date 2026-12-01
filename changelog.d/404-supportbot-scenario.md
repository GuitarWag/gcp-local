Added minor
- **HelpHive support-bot scenario test.** One test drives the HelpHive
  end-to-end flow against the emulator. The ticket is stored in Firestore
  with the real Go SDK. A Gemini fixture model (gemini-2.0-flash) is
  driven through the real genai SDK: generateContent returns the fixed
  reply after one injected 429 and a retry, streamGenerateContent returns
  chunked replies, and countTokens returns the fixture token count. One
  structured log entry is then written and read back through the official
  high-level logging client. The emulator now serves the logging v2 gRPC
  surface (`WriteLogEntries`, `ListLogEntries`), so real
  `cloud.google.com/go/logging` clients work for log write and read-back.
  Closes #404.
