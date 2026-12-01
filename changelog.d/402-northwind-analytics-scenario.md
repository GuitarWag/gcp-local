Added minor
- **Northwind Analytics scenario test.** A nightly analytics pipeline for
  the fictional company "Northwind Analytics": a Cloud Scheduler job
  triggers a small local handler, which queues one Cloud Tasks task per CSV
  file in a Cloud Storage bucket. Each task loads its CSV rows into a
  BigQuery table and the test checks the aggregate query result and the
  Cloud Logging entries, all driven by real Python SDK clients in the
  Python suite. Closes #402.
