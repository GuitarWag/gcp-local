Added minor
- **KMS console page shows cryptoKey versions.** The KMS page at `/console/kms` now renders the versions of the selected crypto key: number, state, algorithm, protection level, createTime, generateTime and destroyTime (when set), through a new `/console/api/kms/versions` endpoint. Closes #516.
