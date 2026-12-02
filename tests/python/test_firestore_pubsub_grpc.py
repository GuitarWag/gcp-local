import os
import time

import pytest


@pytest.fixture
def firestore_emulator_env(emulator):
    os.environ["FIRESTORE_EMULATOR_HOST"] = emulator["host"]
    yield emulator
    os.environ.pop("FIRESTORE_EMULATOR_HOST", None)


def test_firestore_set_get_via_sdk(firestore_emulator_env):
    from google.cloud import firestore

    client = firestore.Client(project="local-project")
    doc = client.collection("py-coll").document("alice")
    doc.set({"name": "Alice", "age": 30, "tags": ["a", "b"]})
    snap = doc.get()
    data = snap.to_dict()
    assert data["name"] == "Alice"
    assert data["age"] == 30
    assert data["tags"] == ["a", "b"]
    doc.delete()


def test_firestore_aggregations_via_sdk(firestore_emulator_env):
    from google.cloud import firestore

    client = firestore.Client(project="local-project")
    populations = {
        "agg-city-1": 1000,
        "agg-city-2": 2000,
        "agg-city-3": 3000,
        "agg-city-4": 500,
    }

    try:
        for doc_id, population in populations.items():
            client.collection("agg-cities").document(doc_id).set({"population": population})

        count_results = client.collection("agg-cities").count("total_cities").get()
        assert len(count_results) == 1
        assert len(count_results[0]) == 1
        assert count_results[0][0].alias == "total_cities"
        assert count_results[0][0].value == len(populations)

        sum_results = client.collection("agg-cities").sum("population", "total_population").get()
        assert len(sum_results) == 1
        assert len(sum_results[0]) == 1
        assert sum_results[0][0].alias == "total_population"
        assert sum_results[0][0].value == sum(populations.values())

        avg_results = client.collection("agg-cities").avg("population", "avg_population").get()
        assert len(avg_results) == 1
        assert len(avg_results[0]) == 1
        assert avg_results[0][0].alias == "avg_population"
        assert avg_results[0][0].value == pytest.approx(sum(populations.values()) / len(populations))
    finally:
        for doc_id in populations:
            client.collection("agg-cities").document(doc_id).delete()


def test_firestore_filtered_aggregation_via_sdk(firestore_emulator_env):
    from google.cloud import firestore

    client = firestore.Client(project="local-project")
    populations = {
        "agg-filter-1": 250,
        "agg-filter-2": 500,
        "agg-filter-3": 1000,
        "agg-filter-4": 100,
    }

    try:
        for doc_id, population in populations.items():
            client.collection("agg-filter").document(doc_id).set({"population": population})

        query = client.collection("agg-filter").where("population", ">", 200)

        count_results = query.count("total_cities").get()
        assert len(count_results) == 1
        assert count_results[0][0].alias == "total_cities"
        assert count_results[0][0].value == 3

        sum_results = query.sum("population", "total_population").get()
        assert sum_results[0][0].alias == "total_population"
        assert sum_results[0][0].value == 1750

        avg_results = query.avg("population", "avg_population").get()
        assert avg_results[0][0].alias == "avg_population"
        assert avg_results[0][0].value == pytest.approx(1750 / 3)
    finally:
        for doc_id in populations:
            client.collection("agg-filter").document(doc_id).delete()


def test_firestore_mixed_type_sum_via_sdk(firestore_emulator_env):
    from google.cloud import firestore

    client = firestore.Client(project="local-project")

    try:
        int_doc = client.collection("agg-mix").document("int-doc")
        float_doc = client.collection("agg-mix").document("float-doc")
        int_doc.set({"population": 100})
        float_doc.set({"population": 2.5})

        sum_results = client.collection("agg-mix").sum("population", "total").get()
        assert len(sum_results) == 1
        assert len(sum_results[0]) == 1
        assert sum_results[0][0].alias == "total"
        assert sum_results[0][0].value == 102.5
    finally:
        client.collection("agg-mix").document("int-doc").delete()
        client.collection("agg-mix").document("float-doc").delete()


def test_firestore_where_clause_rejected_via_sdk(firestore_emulator_env):
    from google.cloud import firestore
    from google.api_core.exceptions import InvalidArgument

    client = firestore.Client(project="local-project")

    try:
        client.collection("agg-mix").document("where-doc").set({"population": 100})

        with pytest.raises(InvalidArgument):
            client.collection("agg-mix").where("population", ">", 0).get()
    finally:
        client.collection("agg-mix").document("where-doc").delete()


def test_firestore_select_clause_rejected_via_sdk(firestore_emulator_env):
    from google.cloud import firestore
    from google.api_core.exceptions import InvalidArgument

    client = firestore.Client(project="local-project")

    try:
        client.collection("agg-mix").document("select-doc").set({"population": 100})

        with pytest.raises(InvalidArgument):
            client.collection("agg-mix").select(["population"]).get()
    finally:
        client.collection("agg-mix").document("select-doc").delete()


def test_firestore_list_collection_ids_via_sdk(firestore_emulator_env):
    from google.cloud import firestore

    client = firestore.Client(project="local-project")

    try:
        client.collection("collids-rootcoll").document("root-doc").set({"key": "value"})
        parent_ref = client.collection("collids-outer").document("parent")
        parent_ref.set({"key": "value"})
        parent_ref.collection("collids-outer-sub").document("child").set({"key": "value"})

        root_ids = [coll.id for coll in client.collections()]
        assert "collids-rootcoll" in root_ids
        assert "collids-outer" in root_ids
        assert "collids-outer-sub" not in root_ids

        sub_ids = [coll.id for coll in parent_ref.collections()]
        assert sub_ids == ["collids-outer-sub"]
    finally:
        client.collection("collids-rootcoll").document("root-doc").delete()
        parent_ref = client.collection("collids-outer").document("parent")
        parent_ref.collection("collids-outer-sub").document("child").delete()
        parent_ref.delete()


def test_firestore_partition_query_via_sdk(firestore_emulator_env):
    from google.cloud import firestore

    client = firestore.Client(project="local-project")
    landmark_ids = [f"lm-{i:02d}" for i in range(1, 9)]

    try:
        for doc_id in landmark_ids:
            client.collection("partition-landmarks").document(doc_id).set({"notable": True})

        partitions = list(client.collection_group("partition-landmarks").get_partitions(4))
        assert len(partitions) >= 2

        docs_in_partitions = []
        for partition in partitions:
            docs = list(partition.query().get())
            docs_in_partitions.extend(doc.id for doc in docs)

        assert sorted(docs_in_partitions) == sorted(landmark_ids)
    finally:
        for doc_id in landmark_ids:
            client.collection("partition-landmarks").document(doc_id).delete()


def test_firestore_all_descendants_and_cursor_read_via_sdk(firestore_emulator_env):
    from google.cloud import firestore

    client = firestore.Client(project="local-project")

    try:
        root_landmarks = ["lm-1", "lm-2", "lm-3"]
        for doc_id in root_landmarks:
            client.collection("desc-landmarks").document(doc_id).set({"nested_parent": False})
        parent_ref = client.collection("desc-outer").document("nested")
        nested_landmarks = ["lm-4", "lm-5"]
        for doc_id in nested_landmarks:
            parent_ref.collection("desc-landmarks").document(doc_id).set({"nested_parent": True})

        all_docs = list(client.collection_group("desc-landmarks").get())
        assert sorted(doc.id for doc in all_docs) == sorted(root_landmarks + nested_landmarks)
        nested = [doc for doc in all_docs if doc.id in nested_landmarks]
        assert all(doc.reference.path == f"desc-outer/nested/desc-landmarks/{doc.id}" for doc in nested)

        city_ids = ["cursor-city-1", "cursor-city-2", "cursor-city-3", "cursor-city-4"]
        for doc_id in city_ids:
            client.collection("cursor-cities").document(doc_id).set({"name": doc_id})

        snap_2 = client.collection("cursor-cities").document("cursor-city-2").get()
        snap_4 = client.collection("cursor-cities").document("cursor-city-4").get()

        query = client.collection("cursor-cities").order_by("__name__")
        page = list(query.start_at(snap_2).end_at(snap_4).get())
        assert [doc.id for doc in page] == ["cursor-city-2", "cursor-city-3", "cursor-city-4"]

        city_docs_snapshots = [client.collection("cursor-cities").document(doc_id).get() for doc_id in city_ids]
        assert all(snap.exists for snap in city_docs_snapshots)
    finally:
        for doc_id in root_landmarks:
            client.collection("desc-landmarks").document(doc_id).delete()
        parent_ref = client.collection("desc-outer").document("nested")
        for doc_id in ["lm-4", "lm-5"]:
            parent_ref.collection("desc-landmarks").document(doc_id).delete()
        parent_ref.delete()
        for doc_id in ["cursor-city-1", "cursor-city-2", "cursor-city-3", "cursor-city-4"]:
            client.collection("cursor-cities").document(doc_id).delete()


@pytest.fixture
def pubsub_emulator_env(emulator):
    os.environ["PUBSUB_EMULATOR_HOST"] = emulator["host"]
    os.environ["PUBSUB_PROJECT_ID"] = "local-project"
    yield emulator
    os.environ.pop("PUBSUB_EMULATOR_HOST", None)


def test_pubsub_publish_pull_via_sdk(pubsub_emulator_env):
    from google.cloud import pubsub_v1

    publisher = pubsub_v1.PublisherClient()
    subscriber = pubsub_v1.SubscriberClient()
    topic = publisher.topic_path("local-project", "py-grpc-topic")
    sub = subscriber.subscription_path("local-project", "py-grpc-sub")
    publisher.create_topic(request={"name": topic})
    subscriber.create_subscription(request={"name": sub, "topic": topic})

    publisher.publish(topic, b"hello-grpc").result(timeout=5)

    response = subscriber.pull(request={"subscription": sub, "max_messages": 10}, timeout=5)
    assert any(m.message.data == b"hello-grpc" for m in response.received_messages)
    if response.received_messages:
        subscriber.acknowledge(
            request={"subscription": sub, "ack_ids": [m.ack_id for m in response.received_messages]}
        )
