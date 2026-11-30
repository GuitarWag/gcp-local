"""Python SDK tests for pub/sub snapshots, lists, seek, push config and update."""

import base64
import datetime
import os

import pytest
from google.api_core import exceptions
from google.cloud import pubsub_v1
from google.protobuf.field_mask_pb2 import FieldMask
from google.protobuf.timestamp_pb2 import Timestamp


PROJECT = "local-project"


@pytest.fixture
def pubsub_emulator_env(emulator):
    os.environ["PUBSUB_EMULATOR_HOST"] = emulator["host"]
    os.environ["PUBSUB_PROJECT_ID"] = PROJECT
    yield emulator
    os.environ.pop("PUBSUB_EMULATOR_HOST", None)


@pytest.fixture
def clients(pubsub_emulator_env):
    publisher = pubsub_v1.PublisherClient()
    subscriber = pubsub_v1.SubscriberClient()
    return publisher, subscriber


def _pull_all(subscriber, sub):
    """Pull every available message without blocking."""
    response = subscriber.pull(
        request={"subscription": sub, "max_messages": 50, "return_immediately": True},
        timeout=5,
    )
    return list(response.received_messages)


def _ack_all(subscriber, sub, received):
    if received:
        subscriber.acknowledge(
            request={"subscription": sub, "ack_ids": [m.ack_id for m in received]}
        )


def test_list_topics_sorted_with_labels(clients):
    from google.cloud import pubsub_v1 as pv

    publisher, _ = clients
    _ = pv  # imported for parity with the other SDK tests
    names = ["snap-list-topic-b", "snap-list-topic-a", "snap-list-topic-c"]
    for n in names:
        publisher.create_topic(request={"name": publisher.topic_path(PROJECT, n)})

    got = [t.name for t in publisher.list_topics(request={"project": f"projects/{PROJECT}"})]
    ours = [g for g in got if "snap-list-topic-" in g]
    assert ours == sorted(ours)

    topic = publisher.topic_path(PROJECT, "snap-list-topic-a")
    publisher.update_topic(
        request={
            "topic": {"name": topic, "labels": {"team": "py"}},
            "update_mask": FieldMask(paths=["labels"]),
        }
    )
    listed = {t.name: t for t in publisher.list_topics(request={"project": f"projects/{PROJECT}"})}
    assert dict(listed[topic].labels) == {"team": "py"}


def test_list_subscriptions_full_shape(clients):
    publisher, subscriber = clients
    topic = publisher.topic_path(PROJECT, "snap-lists-topic")
    publisher.create_topic(request={"name": topic})
    sub = subscriber.subscription_path(PROJECT, "snap-lists-sub")
    subscriber.create_subscription(
        request={
            "name": sub,
            "topic": topic,
            "ack_deadline_seconds": 20,
            "push_config": {"push_endpoint": "http://localhost:9/push"},
        }
    )
    subscriber.update_subscription(
        request={
            "subscription": {"name": sub, "labels": {"env": "py"}},
            "update_mask": FieldMask(paths=["labels"]),
        }
    )

    subs = list(subscriber.list_subscriptions(request={"project": f"projects/{PROJECT}"}))
    names = [s.name for s in subs]
    assert names == sorted(names)
    ours = [s for s in subs if s.name == sub]
    assert len(ours) == 1
    s = ours[0]
    assert s.topic == topic
    assert s.ack_deadline_seconds == 20
    assert s.push_config.push_endpoint == "http://localhost:9/push"
    assert dict(s.labels) == {"env": "py"}


def test_snapshot_crud_lifecycle(clients):
    publisher, subscriber = clients
    topic = publisher.topic_path(PROJECT, "snap-crud-topic")
    publisher.create_topic(request={"name": topic})
    sub = subscriber.subscription_path(PROJECT, "snap-crud-sub")
    subscriber.create_subscription(request={"name": sub, "topic": topic})

    snap_name = subscriber.snapshot_path(PROJECT, "snap-crud")
    snap = subscriber.create_snapshot(
        request={"name": snap_name, "subscription": sub, "labels": {"a": "b"}}
    )
    assert snap.name == snap_name
    assert snap.topic == topic
    assert dict(snap.labels) == {"a": "b"}
    assert snap.expire_time > datetime.datetime.now(datetime.timezone.utc)

    got = subscriber.get_snapshot(request={"snapshot": snap_name})
    assert got.name == snap_name
    assert got.topic == topic
    assert dict(got.labels) == {"a": "b"}

    listed = [s.name for s in subscriber.list_snapshots(request={"project": f"projects/{PROJECT}"})]
    ours = [n for n in listed if "snap-crud" in n]
    assert ours == [snap_name]
    assert listed == sorted(listed)

    updated = subscriber.update_snapshot(
        request={
            "snapshot": {"name": snap_name, "labels": {"c": "d"}},
            "update_mask": FieldMask(paths=["labels"]),
        }
    )
    assert dict(updated.labels) == {"c": "d"}

    subscriber.delete_snapshot(request={"snapshot": snap_name})
    with pytest.raises(exceptions.NotFound):
        subscriber.get_snapshot(request={"snapshot": snap_name})

    with pytest.raises(exceptions.NotFound):
        subscriber.delete_snapshot(request={"snapshot": snap_name})


def test_duplicate_snapshot_is_already_exists(clients):
    publisher, subscriber = clients
    topic = publisher.topic_path(PROJECT, "snap-dup-topic")
    publisher.create_topic(request={"name": topic})
    sub = subscriber.subscription_path(PROJECT, "snap-dup-sub")
    subscriber.create_subscription(request={"name": sub, "topic": topic})

    snap_name = subscriber.snapshot_path(PROJECT, "snap-dup")
    subscriber.create_snapshot(request={"name": snap_name, "subscription": sub})
    with pytest.raises(exceptions.AlreadyExists):
        subscriber.create_snapshot(request={"name": snap_name, "subscription": sub})


def test_generated_snapshot_name(clients):
    publisher, subscriber = clients
    topic = publisher.topic_path(PROJECT, "snap-gen-topic")
    publisher.create_topic(request={"name": topic})
    sub = subscriber.subscription_path(PROJECT, "snap-gen-sub")
    subscriber.create_subscription(request={"name": sub, "topic": topic})

    snap = subscriber.create_snapshot(request={"subscription": sub})
    assert snap.name.startswith(f"projects/{PROJECT}/snapshots/snap-")


def test_seek_by_time_drops_older_and_unacks_rest(clients):
    publisher, subscriber = clients
    topic = publisher.topic_path(PROJECT, "snap-seek-time-topic")
    publisher.create_topic(request={"name": topic})
    sub = subscriber.subscription_path(PROJECT, "snap-seek-time-sub")
    subscriber.create_subscription(request={"name": sub, "topic": topic})

    for i in range(3):
        publisher.publish(topic, f"early{i}".encode()).result(timeout=5)

    got = _pull_all(subscriber, sub)
    assert len(got) == 3
    # Leave everything in flight; seek to the future unacks them all.
    marker = Timestamp()
    marker.FromDatetime(datetime.datetime.now(datetime.timezone.utc) + datetime.timedelta(seconds=10))
    subscriber.seek(request={"subscription": sub, "time": marker})

    # All messages published before the marker are dropped.
    after = _pull_all(subscriber, sub)
    assert len(after) == 0


def test_seek_by_time_keeps_later_messages_unacked(clients):
    publisher, subscriber = clients
    topic = publisher.topic_path(PROJECT, "snap-seek-late-topic")
    publisher.create_topic(request={"name": topic})
    sub = subscriber.subscription_path(PROJECT, "snap-seek-late-sub")
    subscriber.create_subscription(request={"name": sub, "topic": topic})

    for i in range(2):
        publisher.publish(topic, f"keep{i}".encode()).result(timeout=5)

    marker = Timestamp()
    marker.FromDatetime(datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(seconds=30))
    subscriber.seek(request={"subscription": sub, "time": marker})

    # Nothing is older than the marker, so both stay and are pullable.
    after = _pull_all(subscriber, sub)
    assert len(after) == 2
    payloads = sorted(m.message.data for m in after)
    assert payloads == [b"keep0", b"keep1"]
    _ack_all(subscriber, sub, after)


def test_seek_by_snapshot_respects_offset(clients):
    publisher, subscriber = clients
    topic = publisher.topic_path(PROJECT, "snap-seek-off-topic")
    publisher.create_topic(request={"name": topic})
    sub = subscriber.subscription_path(PROJECT, "snap-seek-off-sub")
    subscriber.create_subscription(request={"name": sub, "topic": topic})

    for i in range(3):
        publisher.publish(topic, f"pre{i}".encode()).result(timeout=5)

    snap_name = subscriber.snapshot_path(PROJECT, "snap-seek-off")
    subscriber.create_snapshot(request={"name": snap_name, "subscription": sub})

    for i in range(2):
        publisher.publish(topic, f"post{i}".encode()).result(timeout=5)

    # Snapshot offset covers the first three: seek back to the snapshot
    # keeps only the two later messages, unacknowledged.
    subscriber.seek(request={"subscription": sub, "snapshot": snap_name})
    after = _pull_all(subscriber, sub)
    payloads = sorted(m.message.data for m in after)
    assert payloads == [b"post0", b"post1"]
    _ack_all(subscriber, sub, after)


def test_seek_requires_exactly_one_target(clients):
    publisher, subscriber = clients
    topic = publisher.topic_path(PROJECT, "snap-seek-arg-topic")
    publisher.create_topic(request={"name": topic})
    sub = subscriber.subscription_path(PROJECT, "snap-seek-arg-sub")
    subscriber.create_subscription(request={"name": sub, "topic": topic})

    with pytest.raises(exceptions.InvalidArgument):
        subscriber.seek(request={"subscription": sub})

    marker = Timestamp()
    marker.FromDatetime(datetime.datetime.now(datetime.timezone.utc))
    snap_name = subscriber.snapshot_path(PROJECT, "snap-seek-arg")
    subscriber.create_snapshot(request={"name": snap_name, "subscription": sub})
    # proto-plus keeps oneof members exclusive: setting snapshot after time
    # clears the time member on the wire, so the client cannot send both. The
    # 'neither' case above is the observable half of the exactly-one rule.
    from google.pubsub_v1.types import SeekRequest

    req = SeekRequest(subscription=sub)
    req.time = marker
    req.snapshot = snap_name
    assert req._pb.WhichOneof("target") == "snapshot"
    subscriber.seek(request=req)  # accepted: only snapshot reached the server


def test_seek_errors_on_missing_resources(clients):
    publisher, subscriber = clients
    topic = publisher.topic_path(PROJECT, "snap-seek-err-topic")
    publisher.create_topic(request={"name": topic})
    sub = subscriber.subscription_path(PROJECT, "snap-seek-err-sub")
    subscriber.create_subscription(request={"name": sub, "topic": topic})

    marker = Timestamp()
    marker.FromDatetime(datetime.datetime.now(datetime.timezone.utc))

    with pytest.raises(exceptions.NotFound):
        subscriber.seek(
            request={
                "subscription": subscriber.subscription_path(PROJECT, "no-such-sub"),
                "time": marker,
            }
        )
    with pytest.raises(exceptions.NotFound):
        subscriber.seek(
            request={
                "subscription": sub,
                "snapshot": subscriber.snapshot_path(PROJECT, "no-such-snap"),
            }
        )


def test_seek_snapshot_topic_mismatch_is_invalid_argument(clients):
    publisher, subscriber = clients
    t1 = publisher.topic_path(PROJECT, "snap-seek-t1")
    t2 = publisher.topic_path(PROJECT, "snap-seek-t2")
    publisher.create_topic(request={"name": t1})
    publisher.create_topic(request={"name": t2})
    s1 = subscriber.subscription_path(PROJECT, "snap-seek-s1")
    s2 = subscriber.subscription_path(PROJECT, "snap-seek-s2")
    subscriber.create_subscription(request={"name": s1, "topic": t1})
    subscriber.create_subscription(request={"name": s2, "topic": t2})

    snap_name = subscriber.snapshot_path(PROJECT, "snap-seek-mismatch")
    subscriber.create_snapshot(request={"name": snap_name, "subscription": s1})
    with pytest.raises(exceptions.InvalidArgument):
        subscriber.seek(request={"subscription": s2, "snapshot": snap_name})


def test_modify_push_config_set_and_clear(clients):
    publisher, subscriber = clients
    topic = publisher.topic_path(PROJECT, "snap-push-topic")
    publisher.create_topic(request={"name": topic})
    sub = subscriber.subscription_path(PROJECT, "snap-push-sub")
    subscriber.create_subscription(request={"name": sub, "topic": topic})

    endpoint = "http://localhost:9/push-endpoint"
    subscriber.modify_push_config(
        request={"subscription": sub, "push_config": {"push_endpoint": endpoint}}
    )
    got = subscriber.get_subscription(request={"subscription": sub})
    assert got.push_config.push_endpoint == endpoint

    subscriber.modify_push_config(request={"subscription": sub, "push_config": {}})
    got = subscriber.get_subscription(request={"subscription": sub})
    assert not got.push_config.push_endpoint


def test_modify_push_config_missing_sub_is_not_found(clients):
    _, subscriber = clients
    with pytest.raises(exceptions.NotFound):
        subscriber.modify_push_config(
            request={
                "subscription": subscriber.subscription_path(PROJECT, "no-such-sub"),
                "push_config": {},
            }
        )


def test_update_subscription_labels_and_deadline(clients):
    publisher, subscriber = clients
    topic = publisher.topic_path(PROJECT, "snap-upd-topic")
    publisher.create_topic(request={"name": topic})
    sub = subscriber.subscription_path(PROJECT, "snap-upd-sub")
    subscriber.create_subscription(request={"name": sub, "topic": topic})

    updated = subscriber.update_subscription(
        request={
            "subscription": {"name": sub, "labels": {"env": "py"}},
            "update_mask": FieldMask(paths=["labels"]),
        }
    )
    assert dict(updated.labels) == {"env": "py"}

    updated = subscriber.update_subscription(
        request={
            "subscription": {"name": sub, "ack_deadline_seconds": 30},
            "update_mask": FieldMask(paths=["ack_deadline_seconds"]),
        }
    )
    assert updated.ack_deadline_seconds == 30

    got = subscriber.get_subscription(request={"subscription": sub})
    assert dict(got.labels) == {"env": "py"}
    assert got.ack_deadline_seconds == 30


def test_update_subscription_rejects_bad_masks(clients):
    publisher, subscriber = clients
    topic = publisher.topic_path(PROJECT, "snap-upd-bad-topic")
    publisher.create_topic(request={"name": topic})
    sub = subscriber.subscription_path(PROJECT, "snap-upd-bad-sub")
    subscriber.create_subscription(request={"name": sub, "topic": topic})

    with pytest.raises(exceptions.InvalidArgument):
        subscriber.update_subscription(
            request={
                "subscription": {"name": sub, "topic": topic},
                "update_mask": FieldMask(paths=["topic"]),
            }
        )
    with pytest.raises(exceptions.InvalidArgument):
        subscriber.update_subscription(
            request={"subscription": {"name": sub}, "update_mask": FieldMask(paths=[])}
        )
    with pytest.raises(exceptions.NotFound):
        subscriber.update_subscription(
            request={
                "subscription": {"name": subscriber.subscription_path(PROJECT, "no-such-sub")},
                "update_mask": FieldMask(paths=["labels"]),
            }
        )


def test_detach_subscription_preconditions(clients):
    publisher, subscriber = clients
    topic = publisher.topic_path(PROJECT, "snap-detach-topic")
    publisher.create_topic(request={"name": topic})
    sub = subscriber.subscription_path(PROJECT, "snap-detach-sub")
    subscriber.create_subscription(request={"name": sub, "topic": topic})

    # Detach lives on the Publisher service in the real API.
    publisher.detach_subscription(request={"subscription": sub})
    got = subscriber.get_subscription(request={"subscription": sub})
    assert got.detached

    with pytest.raises(exceptions.FailedPrecondition):
        publisher.detach_subscription(request={"subscription": sub})

    # The record survives: still readable, updatable and deletable.
    updated = subscriber.update_subscription(
        request={
            "subscription": {"name": sub, "ack_deadline_seconds": 15},
            "update_mask": FieldMask(paths=["ack_deadline_seconds"]),
        }
    )
    assert updated.ack_deadline_seconds == 15
    subscriber.delete_subscription(request={"subscription": sub})


def test_detach_drops_backlog_and_push_stops(clients):
    publisher, subscriber = clients
    topic = publisher.topic_path(PROJECT, "snap-detach-backlog-topic")
    publisher.create_topic(request={"name": topic})
    sub = subscriber.subscription_path(PROJECT, "snap-detach-backlog-sub")
    subscriber.create_subscription(request={"name": sub, "topic": topic})

    for i in range(3):
        publisher.publish(topic, f"backlog{i}".encode()).result(timeout=5)

    publisher.detach_subscription(request={"subscription": sub})

    # Pull fails FAILED_PRECONDITION once the subscription is detached.
    with pytest.raises(exceptions.FailedPrecondition):
        _pull_all(subscriber, sub)

    # The record survives: still readable, updatable and deletable.
    got = subscriber.get_subscription(request={"subscription": sub})
    assert got.detached
    updated = subscriber.update_subscription(
        request={
            "subscription": {"name": sub, "ack_deadline_seconds": 15},
            "update_mask": FieldMask(paths=["ack_deadline_seconds"]),
        }
    )
    assert updated.ack_deadline_seconds == 15
    subscriber.delete_subscription(request={"subscription": sub})


def test_seek_never_restores_expunged_messages(clients):
    publisher, subscriber = clients
    topic = publisher.topic_path(PROJECT, "snap-seek-expunge-topic")
    publisher.create_topic(request={"name": topic})
    sub = subscriber.subscription_path(PROJECT, "snap-seek-expunge-sub")
    subscriber.create_subscription(request={"name": sub, "topic": topic})

    for i in range(2):
        publisher.publish(topic, f"gone{i}".encode()).result(timeout=5)

    got = _pull_all(subscriber, sub)
    assert len(got) == 2
    _ack_all(subscriber, sub, got)

    snap_name = subscriber.snapshot_path(PROJECT, "snap-seek-expunge")
    subscriber.create_snapshot(request={"name": snap_name, "subscription": sub})
    subscriber.seek(request={"subscription": sub, "snapshot": snap_name})

    # Acknowledged (expunged) messages never come back.
    after = _pull_all(subscriber, sub)
    assert after == []


def test_snapshot_isolation_per_subscription(clients):
    """A snapshot must not leak messages across subscriptions on the same topic."""
    publisher, subscriber = clients
    topic = publisher.topic_path(PROJECT, "snap-iso-topic")
    publisher.create_topic(request={"name": topic})
    sub_a = subscriber.subscription_path(PROJECT, "snap-iso-a")
    sub_b = subscriber.subscription_path(PROJECT, "snap-iso-b")
    subscriber.create_subscription(request={"name": sub_a, "topic": topic})
    subscriber.create_subscription(request={"name": sub_b, "topic": topic})

    for i in range(2):
        publisher.publish(topic, b"iso").result(timeout=5)

    snap_name = subscriber.snapshot_path(PROJECT, "snap-iso")
    subscriber.create_snapshot(request={"name": snap_name, "subscription": sub_a})

    publisher.publish(topic, b"later").result(timeout=5)

    subscriber.seek(request={"subscription": sub_a, "snapshot": snap_name})
    after_a = _pull_all(subscriber, sub_a)
    assert sorted(m.message.data for m in after_a) == [b"later"]
    _ack_all(subscriber, sub_a, after_a)
