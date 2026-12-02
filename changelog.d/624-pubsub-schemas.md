Added minor

- **Pub/Sub SchemaService.** The emulator now serves the Pub/Sub SchemaService.
  It creates and gets schemas (FULL and BASIC views, plus a revision by
  revision id), lists schemas and schema revisions (newest first), commits
  and rolls back revisions, deletes schema revisions and deletes schemas, and
  validates schemas and messages. Both gRPC and the REST API are served, with
  AVRO and PROTOCOL_BUFFER schema types. Closes #624.
