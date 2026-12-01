Added minor
- **Tasklytics TypeScript scenario.** New TypeScript scenario test for the
  fictional product "Tasklytics", a small SaaS backend. Its Cloud Run signup
  handler reads a JWT signing secret from Secret Manager, writes the user to
  Firestore and queues a welcome-email task in Cloud Tasks. The test runs in
  the normal TypeScript vitest suite. Closes #403.
