Added minor
- **Pub/Sub REST list endpoints.** The emulator now serves GET /v1/projects/{project}/topics and GET /v1/projects/{project}/subscriptions with sorted entries. The topics list supports pageSize/pageToken paging; paging for the subscriptions list lands with the next PR of the sequence. The topics list serialises name-only entries.
