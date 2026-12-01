"""Python SDK tests for the Bigtable ReadModifyWriteRow + PingAndWarm data path.

Covers the data plane that the high-level Client's AppendRow commits through
(the new data client, ``google.cloud.bigtable.data``, under the hood):
increment and append rules on unset and existing cells, PingAndWarm for
client connect, and the two documented failure modes (unknown table, increment
on a non-8-byte cell). A failed ReadModifyWriteRow must persist nothing.
"""

import os
import struct

import pytest
from google.api_core.exceptions import InvalidArgument, NotFound
from google.auth.credentials import AnonymousCredentials
from google.cloud.bigtable.client import Client

PROJECT = "local-project"
INSTANCE_ID = "testinst"
FAMILY = "cf"


@pytest.fixture()
def client(emulator):
    """High-level bigtable client pointed at the emulator.

    The SDK reads BIGTABLE_EMULATOR_HOST at client construction time, so the
    variable is set here (inside the module) and restored on teardown.
    """
    old = os.environ.get("BIGTABLE_EMULATOR_HOST")
    os.environ["BIGTABLE_EMULATOR_HOST"] = emulator["host"]
    try:
        yield Client(project=PROJECT, credentials=AnonymousCredentials(), admin=True)
    finally:
        if old is not None:
            os.environ["BIGTABLE_EMULATOR_HOST"] = old
        else:
            os.environ.pop("BIGTABLE_EMULATOR_HOST", None)


def _make_table(client, table_id):
    instance = client.instance(INSTANCE_ID)
    table = instance.table(table_id)
    table.create(column_families={FAMILY: None})
    return table


def _int_from_cell(raw):
    return struct.unpack(">q", raw)[0]


def _latest_cell(row, column):
    return row.find_cells(FAMILY, column)[0].value


def test_ping_and_warm_answered(client):
    instance = client.instance(INSTANCE_ID)
    assert client.table_data_client.ping_and_warm(name=instance.name) is not None


def test_increment_unset_then_existing(client):
    table = _make_table(client, "rmw-inc")

    row = table.append_row("rmw-inc-cell")
    row.increment_cell_value(FAMILY, b"counter", 5)
    row.commit()

    got = table.read_row("rmw-inc-cell")
    assert got is not None
    assert _int_from_cell(_latest_cell(got, b"counter")) == 5

    row = table.append_row("rmw-inc-cell")
    row.increment_cell_value(FAMILY, b"counter", 3)
    row.commit()

    got = table.read_row("rmw-inc-cell")
    assert got is not None
    assert _int_from_cell(_latest_cell(got, b"counter")) == 8


def test_append_unset_then_existing(client):
    table = _make_table(client, "rmw-app")

    row = table.append_row("rmw-append-cell")
    row.append_cell_value(FAMILY, b"payload", b"abc")
    row.commit()

    got = table.read_row("rmw-append-cell")
    assert got is not None
    assert _latest_cell(got, b"payload") == b"abc"

    row = table.append_row("rmw-append-cell")
    row.append_cell_value(FAMILY, b"payload", b"def")
    row.commit()

    got = table.read_row("rmw-append-cell")
    assert got is not None
    assert _latest_cell(got, b"payload") == b"abcdef"


def test_rmw_unknown_table_not_found(client):
    instance = client.instance(INSTANCE_ID)
    table = instance.table("rmw-missing")
    row = table.append_row("rmw-missing-row")
    row.increment_cell_value(FAMILY, b"counter", 1)
    with pytest.raises(NotFound):
        row.commit()


def test_increment_on_non_8byte_cell_rejected(client):
    table = _make_table(client, "rmw-bad")

    # seed a non-8-byte cell
    row = table.append_row("rmw-bad-row")
    row.append_cell_value(FAMILY, b"bad", b"abc")
    row.commit()

    got = table.read_row("rmw-bad-row")
    assert got is not None
    assert _latest_cell(got, b"bad") == b"abc"

    row = table.append_row("rmw-bad-row")
    row.increment_cell_value(FAMILY, b"bad", 1)
    with pytest.raises(InvalidArgument):
        row.commit()

    # nothing was written
    got = table.read_row("rmw-bad-row")
    assert got is not None
    assert _latest_cell(got, b"bad") == b"abc"
