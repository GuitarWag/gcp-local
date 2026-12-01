from google.cloud.exceptions import Conflict, NotFound


def test_storage_bucket_and_object_roundtrip(storage_client):
    bucket = storage_client.bucket("py-bucket")
    bucket.create()

    blob = bucket.blob("greeting.txt")
    blob.upload_from_string("hello from python", content_type="text/plain")

    fetched = bucket.blob("greeting.txt").download_as_bytes()
    assert fetched == b"hello from python"

    names = [b.name for b in storage_client.list_blobs("py-bucket")]
    assert names == ["greeting.txt"]

    bucket.blob("greeting.txt").delete()
    bucket.delete()


def test_storage_missing_object_raises_not_found(storage_client):
    bucket = storage_client.bucket("py-bucket-2")
    bucket.create()
    try:
        try:
            bucket.blob("nope").reload()
            assert False, "expected NotFound"
        except NotFound as exc:
            assert exc.errors[0]["reason"] == "notFound"
            assert exc.errors[0]["domain"] == "global"
    finally:
        bucket.delete()


def test_storage_duplicate_bucket_raises_conflict(storage_client):
    bucket = storage_client.bucket("py-bucket-dup")
    bucket.create()
    try:
        try:
            bucket.create()
            assert False, "expected Conflict"
        except Conflict as exc:
            assert exc.errors[0]["reason"] == "duplicate"
    finally:
        bucket.delete()
