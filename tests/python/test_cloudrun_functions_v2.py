"""Python SDK tests for the Cloud Functions v2 surface.

The emulator fixture comes from conftest.py; the SDK is pointed at the
emulator host, same as the sibling SDK-backed tests.
"""

import requests
import pytest
from google.api_core.exceptions import NotFound
from google.auth.credentials import AnonymousCredentials
from google.cloud import functions_v2
from google.cloud.location import locations_pb2
from google.protobuf.field_mask_pb2 import FieldMask

PROJECT = "local-project"
LOCATION = "us-central1"
PARENT = f"projects/{PROJECT}/locations/{LOCATION}"


def _client(emulator_url):
    return functions_v2.FunctionServiceClient(
        credentials=AnonymousCredentials(),
        client_options={"api_endpoint": emulator_url},
        transport="rest",
    )


def _function(function_name, runtime):
    return functions_v2.Function(
        name=function_name,
        build_config=functions_v2.BuildConfig(
            runtime=runtime,
            entry_point="hello",
        ),
    )


def test_list_locations(emulator_url):
    client = _client(emulator_url)
    resp = client.list_locations(
        request=locations_pb2.ListLocationsRequest(
            name=f"projects/{PROJECT}",
        ),
    )
    names = [loc.name for loc in resp.locations]
    assert PARENT in names, names


def test_list_runtimes(emulator_url):
    client = _client(emulator_url)
    resp = client.list_runtimes(parent=PARENT)
    names = [rt.name for rt in resp.runtimes]
    assert "nodejs20" in names, names
    assert "python312" in names, names
    assert "go1.22" in names, names
    assert "java21" in names, names


def test_generate_upload_url_accepts_zip_put(emulator_url):
    client = _client(emulator_url)
    resp = client.generate_upload_url(
        request=functions_v2.GenerateUploadUrlRequest(parent=PARENT),
    )
    assert resp.upload_url
    assert resp.storage_source.bucket == "functions-sources", resp.storage_source

    zip_bytes = b"PK\x03\x04fake-zip-content"
    r = requests.put(
        resp.upload_url,
        data=zip_bytes,
        headers={"Content-Type": "application/zip"},
    )
    assert r.status_code == 200, r.text


def test_create_function_polls_operation_to_done(emulator_url):
    client = _client(emulator_url)
    fn = _function(f"{PARENT}/functions/py-create", "python312")
    op = client.create_function(
        request=functions_v2.CreateFunctionRequest(parent=PARENT, function=fn),
    )
    result = op.result(timeout=30)
    assert result.name == f"{PARENT}/functions/py-create"


def test_get_and_list_operations(emulator_url):
    client = _client(emulator_url)
    ops = client.list_operations(request={"name": PARENT})
    assert ops.operations, "expected recorded operations"
    first = ops.operations[0]

    op = client.get_operation(request={"name": first.name})
    assert op.name == first.name
    assert op.done


def test_patch_function_polls_operation_to_done(emulator_url):
    client = _client(emulator_url)
    function_name = f"{PARENT}/functions/py-patch"

    create_op = client.create_function(
        request=functions_v2.CreateFunctionRequest(
            parent=PARENT,
            function=_function(function_name, "python312"),
        ),
    )
    created = create_op.result(timeout=30)
    assert created.name == function_name

    patch_op = client.update_function(
        request=functions_v2.UpdateFunctionRequest(
            function=_function(function_name, "nodejs20"),
            update_mask=FieldMask(paths=["build_config"]),
        ),
    )
    patched = patch_op.result(timeout=30)
    assert patched.name == function_name
    assert patched.build_config.runtime == "nodejs20"

    result = client.get_function(name=function_name)
    assert result.build_config.runtime == "nodejs20"


def test_delete_function_polls_operation_to_done(emulator_url):
    client = _client(emulator_url)
    function_name = f"{PARENT}/functions/py-delete"

    create_op = client.create_function(
        request=functions_v2.CreateFunctionRequest(
            parent=PARENT,
            function=_function(function_name, "python312"),
        ),
    )
    created = create_op.result(timeout=30)
    assert created.name == function_name

    delete_op = client.delete_function(
        request=functions_v2.DeleteFunctionRequest(name=function_name),
    )
    delete_op.result(timeout=30)

    with pytest.raises(NotFound):
        client.get_function(name=function_name)
