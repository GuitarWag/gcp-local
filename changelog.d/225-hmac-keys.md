Added minor
- **GCS HMAC keys.** The emulator now serves the GCS HMAC key surface:
  create, list, get, update and delete under
  `/storage/v1/projects/{project}/hmacKeys`, plus the project service
  account endpoint. S3-interop tools and the real Go, Python and
  TypeScript storage SDKs can create and rotate HMAC keys against
  gcp-local. Closes #225.
