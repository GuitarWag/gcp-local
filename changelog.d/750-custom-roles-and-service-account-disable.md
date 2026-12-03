Added minor

- **Custom IAM roles and service-account disable/enable.** The emulator
  now serves project-level custom roles through the iam v1 `projects.roles`
  endpoints (create/get/list/patch/delete/undelete), with soft delete and
  undelete, `showDeleted` listing, BASIC/FULL views and etag checks. It now
  also serves the predefined-role catalog through `roles` get/list and the
  grantable-roles query. Service accounts gain `:disable` and `:enable`
  actions, and signJwt, generateAccessToken, generateIdToken and signBlob on
  a disabled account return 404 "Account disabled", as the real API does.
  Closes #750.
