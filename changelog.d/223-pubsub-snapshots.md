Added minor
- **Pub/Sub snapshots, seek and update methods.** The Pub/Sub emulator now
  serves the gRPC methods UpdateTopic, ListTopicSubscriptions,
  ListTopicSnapshots, DetachSubscription, ListSubscriptions,
  UpdateSubscription, ModifyPushConfig, Seek, CreateSnapshot, GetSnapshot,
  ListSnapshots, UpdateSnapshot and DeleteSnapshot, plus the REST /v1
  project-level list endpoints and snapshot CRUD. Snapshots store name,
  topic, expireTime and labels; seek accepts a time or a snapshot name.
  Detached subscriptions reject pull and streaming pull with
  FAILED_PRECONDITION. Closes #223.
