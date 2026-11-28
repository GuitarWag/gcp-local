Fixed patch
- **GCS error reasons.** GCS error responses now carry the `errors` array with `reason`, `domain` and `message` (400 `invalid`, 404 `notFound`, 409 `duplicate`, 405 `httpMethodNotAllowed`, 500 `internalError`), so SDKs and harnesses that read the reason see it. Closes #161.
