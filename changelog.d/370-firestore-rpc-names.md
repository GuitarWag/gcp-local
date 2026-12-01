Changed patch

- **Firestore lint exclusion.** revive no longer flags findings that name the wire-RPC spelling `ListCollectionIds` under `internal/services/firestore/`. The generated Firestore pb interface fixes that spelling, so interface satisfaction and the naming rule conflict. The exclusion matches only findings that name the generated spelling, so other var-naming violations in the package stay reported. Closes #370.
