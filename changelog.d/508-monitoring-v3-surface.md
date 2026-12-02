Added minor

The monitoring service now serves more of the monitoring v3 REST surface beyond time series, all on `/v3/projects/{p}`. Metric descriptors are now create/get/list/delete with duplicate-409 handling, with monitored resource descriptors and notification channel descriptors alongside them. Alert policies are created, read, listed, patched (with updateMask) and deleted, alerts are read-only (list and get), and notification channels can be created, read, listed, patched and deleted, including force-deleting a channel still referenced by an alert policy. Closes #508.
