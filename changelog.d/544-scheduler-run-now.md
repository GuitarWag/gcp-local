Added minor

- **Scheduler console: Run now.** The scheduler page in the web console shows a per-job "Run now" button that fires the job immediately through `POST /console/api/scheduler/run?name=<job>`, and shows the fired outcome inline. Unknown jobs return a 404 and jobs with no HTTP target return a 400, both with GCP-style error bodies. Closes #544.
