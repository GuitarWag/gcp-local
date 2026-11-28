Fixed patch
- **Secret Manager.** REST error bodies now carry the `status` field (for example `NOT_FOUND` on a missing secret), matching the real API. Closes #162.
