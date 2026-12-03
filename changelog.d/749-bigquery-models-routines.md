Added minor

- **BigQuery ML models, routines and service account email.** The emulator
  now serves BigQuery ML models (list/get/patch/delete), user-defined
  routines (insert/list/get/update/delete) and the projects.getServiceAccount
  call on `/bigquery/v2`, so the real SDKs in Go, Python and TypeScript can
  use them. Routine IAM verbs (getIamPolicy/setIamPolicy/testIamPermissions)
  are served on the routine resource paths. Models have no real insert route
  in the API, so tests seed them through the test-only admin route
  POST /admin/bigquery/models. Tracked in #749.
