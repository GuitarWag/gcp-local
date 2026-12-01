import { createRequire } from "node:module";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { Bigtable, v2 } from "@google-cloud/bigtable";

// TypeScript sibling of the Go sibling test
// (tests/go/bigtable_test.go: TestBigtableReadModifyWrite): row-level
// ReadModifyWriteRow through the tabular API, which is backed by the
// BigtableClient (v2). The table and column family are seeded through the
// official BigtableTableAdminClient, mirroring bigtable_admin.spec.ts.

const PROJECT = "local-project";
const INSTANCE_ID = "ts-rmw";
const INSTANCE = `projects/${PROJECT}/instances/${INSTANCE_ID}`;
const TABLE_ID = "rmw";

const NOT_FOUND = 5;
const INVALID_ARGUMENT = 3;

const require = createRequire(import.meta.url);
const bigtablePkgJson = require.resolve("@google-cloud/bigtable/package.json");
const gaxEntry = createRequire(bigtablePkgJson).resolve("google-gax");
const grpcJs = createRequire(gaxEntry)("@grpc/grpc-js");

let admin: InstanceType<typeof v2.BigtableTableAdminClient>;
let bigtable: Bigtable;

beforeAll(async () => {
  process.env.METADATA_SERVER_DETECTION = "none";
  const host = process.env.GCP_LOCAL_HOST;
  if (!host) throw new Error("GCP_LOCAL_HOST not set");
  const [hostname, port] = host.split(":");
  admin = new v2.BigtableTableAdminClient({
    servicePath: hostname,
    port: Number(port),
    sslCreds: grpcJs.credentials.createInsecure(),
  });
  bigtable = new Bigtable({ apiEndpoint: host, projectId: PROJECT });
  await admin.createTable({
    parent: INSTANCE,
    tableId: TABLE_ID,
    table: {
      columnFamilies: { cf: { gcRule: { rule: 1 } } },
    },
  });
});

afterAll(async () => {
  await admin.close();
  await bigtable.close();
});

function row(key: string) {
  return bigtable.instance(INSTANCE_ID).table(TABLE_ID).row(key);
}

describe("ReadModifyWriteRow", () => {
  it("increments an unset cell 0 -> 5, then 5 -> 8, and reads back", async () => {
    const [written05] = await row("rmw-inc").increment("cf:counter", 5);
    expect(written05).toBe(5);

    const [readBack1] = await row("rmw-inc").get();
    expect(readBack1.data.cf.counter[0].value).toBe(5);

    const [written58] = await row("rmw-inc").increment("cf:counter", 3);
    expect(written58).toBe(8);

    const [readBack2] = await row("rmw-inc").get();
    expect(readBack2.data.cf.counter[0].value).toBe(8);
  });

  it("appends to an unset cell: '' -> 'abc', then 'abc' -> 'abcdef', and reads back", async () => {
    const [resp1] = await row("rmw-append").createRules({
      column: "cf:payload",
      append: "abc",
    });
    expect(resp1.row?.families?.length).toBe(1);
    expect(resp1.row?.families?.[0]?.columns?.[0]?.cells?.length).toBe(1);

    const [readBack1] = await row("rmw-append").get();
    expect(readBack1.data.cf.payload[0].value).toBe("abc");

    const [resp2] = await row("rmw-append").createRules({
      column: "cf:payload",
      append: "def",
    });
    expect(resp2.row?.families?.length).toBe(1);
    expect(resp2.row?.families?.[0]?.columns?.[0]?.cells?.length).toBe(1);

    const [readBack2] = await row("rmw-append").get();
    expect(readBack2.data.cf.payload[0].value).toBe("abcdef");
  });

  it("returns NotFound for an unknown table", async () => {
    const missing = bigtable.instance(INSTANCE_ID).table("rmw-missing");
    await expect(
      missing.row("row").increment("cf:counter", 1),
    ).rejects.toMatchObject({ code: NOT_FOUND });
  });

  it("returns InvalidArgument on a non-8-byte cell and writes nothing", async () => {
    await row("rmw-bad").createRules({
      column: "cf:bad",
      append: "abc",
    });

    await expect(
      row("rmw-bad").increment("cf:bad", 1),
    ).rejects.toMatchObject({ code: INVALID_ARGUMENT });

    const [readBack] = await row("rmw-bad").get();
    expect(readBack.data.cf.bad[0].value).toBe("abc");
  });
});
