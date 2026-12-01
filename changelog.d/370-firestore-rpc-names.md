Changed patch

- **Firestore lint exclusion.** revive's var-naming rule no longer flags method names under `internal/services/firestore/`. The generated Firestore pb interface fixes the wire-RPC spelling `ListCollectionIds`, so interface satisfaction and the naming rule conflict. The path-scoped exclusion mirrors the existing spanner exclusion for generated wire-RPC names. Closes #370.
