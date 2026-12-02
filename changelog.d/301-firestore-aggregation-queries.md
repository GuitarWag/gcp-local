Added minor

- **Firestore aggregation, collection-id and partition queries.** gRPC Firestore now serves RunAggregationQuery (count, sum and avg), ListCollectionIds and PartitionQuery, and RunQuery supports collection-group (all_descendants) reads plus startAt/endAt cursor filters. The real Go, Python and TypeScript SDKs' aggregation, collections-listing and partitioned-query reads now work against the emulator. Closes #301.
