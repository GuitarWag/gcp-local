Changed patch
- BigQuery table resources now carry `tableReference` (plus `id`, `type` and epoch-millisecond timestamps), so real SDK clients can create and fetch tables. Query jobs now run for real: `jobs.query` and `jobs.insert` return a `jobReference`, and `jobs.get` plus `jobs.getQueryResults` serve the cached job and rows. Part of #62.
