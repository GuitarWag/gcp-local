Added patch
- **Logging project config SDK tests.** The Python suite drives the logging
  v2 project config surface (logs list and delete, sinks, metrics and
  exclusions) with the REST `google-api-python-client` discovery client, and
  the TypeScript suite covers logs and sinks with `@google-cloud/logging`
  over its REST fallback transport. Closes #160.
