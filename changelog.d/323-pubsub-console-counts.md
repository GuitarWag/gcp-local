Added minor

- **Pub/Sub console counts.** The Pub/Sub console page now shows a per-subscription counts line (`N queued · M inflight`) under each subscription in the list, refreshed on the existing poll, sourced from the same in-memory queue the peek view reads. The new `GET /console/api/pubsub/counts?topic=<full topic name>` endpoint returns the queued and in-flight counts per subscription. Closes #323.
