import { createRequire } from "node:module";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { v2 } from "@google-cloud/bigtable";

// The Python SDK tests (tests/python/test_bigtable_admin.py) cover the same
// admin RPCs; this file asserts the same behaviour through the official
// TypeScript SDK.

const PROJECT = "local-project";
const INSTANCE_ID = "ts-admin";
const INSTANCE = `projects/${PROJECT}/instances/${INSTANCE_ID}`;

const NOT_FOUND = 5;
const INVALID_ARGUMENT = 3;
const FAILED_PRECONDITION = 9;
const ALREADY_EXISTS = 6;
const UNIMPLEMENTED = 12;

type V2 = typeof v2;

function tableName(tableId: string): string {
  return `${INSTANCE}/tables/${tableId}`;
}

function clusterParent(clusterId: string): string {
  return `${INSTANCE}/clusters/${clusterId}`;
}

function backupName(clusterId: string, backupId: string): string {
  return `${clusterParent(clusterId)}/backups/${backupId}`;
}

function expireTs(hours: number): { seconds: number; nanos: number } {
  return { seconds: Math.floor(Date.now() / 1000) + hours * 3600, nanos: 0 };
}

function tsSeconds(ts: { seconds: number | string; nanos?: number | string } | undefined): number {
  if (!ts) return 0;
  return Number(ts.seconds);
}

const require = createRequire(import.meta.url);
const bigtablePkgJson = require.resolve("@google-cloud/bigtable/package.json");
const gaxEntry = createRequire(bigtablePkgJson).resolve("google-gax");
const grpcJs = createRequire(gaxEntry)("@grpc/grpc-js");

const auth = grpcJs.credentials.createInsecure();

let admin: InstanceType<V2["BigtableTableAdminClient"]>;
let data: InstanceType<V2["BigtableClient"]>;

beforeAll(() => {
  process.env.METADATA_SERVER_DETECTION = "none";
  const host = process.env.GCP_LOCAL_HOST;
  if (!host) throw new Error("GCP_LOCAL_HOST not set");
  const [hostname, port] = host.split(":");
  const opts = {
    servicePath: hostname,
    port: Number(port),
    sslCreds: auth,
  };
  admin = new v2.BigtableTableAdminClient(opts);
  data = new v2.BigtableClient(opts);
});

afterAll(async () => {
  await admin.close();
  await data.close();
});

async function makeTable(tableId: string): Promise<string> {
  await admin.createTable({
    parent: INSTANCE,
    tableId,
    table: {
      columnFamilies: { cf: { gcRule: { rule: 1 } } },
    },
  });
  return tableName(tableId);
}

async function setCell(tableId: string, rowKey: string, familyName = "cf"): Promise<number> {
  const ts = Math.floor(Date.now() * 1000);
  await data.mutateRow({
    tableName: tableName(tableId),
    rowKey: Buffer.from(rowKey),
    mutations: [
      {
        setCell: {
          familyName,
          columnQualifier: Buffer.from("q"),
          timestampMicros: ts,
          value: Buffer.from("v"),
        },
      },
    ],
  });
  return 1;
}

async function readCellValue(tableId: string, rowKey: string): Promise<string> {
  const stream = data.readRows({
    tableName: tableName(tableId),
    rows: { rowKeys: [Buffer.from(rowKey)] },
  });
  for await (const r of stream) {
    for (const c of r.chunks ?? []) {
      const fam = c.familyName?.value ?? c.familyName;
      const qual = c.qualifier?.value ?? c.qualifier;
      if (String(fam) === "cf" && String(qual) === "q") {
        return String(c.value);
      }
    }
  }
  throw new Error(`cell cf:q not found in table ${tableId}`);
}

async function expectError(promise: Promise<unknown>, code: number): Promise<void> {
  try {
    await promise;
  } catch (e) {
    expect((e as { code?: number }).code).toBe(code);
    return;
  }
  throw new Error(`expected an error with code ${code}`);
}

async function createBackup(
  clusterId: string,
  backupId: string,
  sourceTable: string,
  hours = 48,
  backupType?: string,
) {
  const [op] = await admin.createBackup({
    parent: clusterParent(clusterId),
    backupId,
    backup: {
      sourceTable,
      expireTime: expireTs(hours),
      ...(backupType ? { backupType } : {}),
    },
  });
  return op;
}

async function getBackupProto(name: string) {
  const [backup] = await admin.getBackup({ name });
  return backup;
}

describe("UpdateTable", () => {
  it("sets and unsets deletion protection", async () => {
    const name = await makeTable("upd-del-prot");

    const [op1] = await admin.updateTable({
      table: { name, deletionProtection: true },
      updateMask: { paths: ["deletion_protection"] },
    });
    expect(op1.done).toBe(true);
    expect(op1.result?.deletionProtection).toBe(true);

    const [fetched1] = await admin.getTable({ name });
    expect(fetched1.deletionProtection).toBe(true);

    const [op2] = await admin.updateTable({
      table: { name, deletionProtection: false },
      updateMask: { paths: ["deletion_protection"] },
    });
    expect(op2.done).toBe(true);
    expect(op2.result?.deletionProtection).toBe(false);

    const [fetched2] = await admin.getTable({ name });
    expect(fetched2.deletionProtection).toBe(false);
  });

  it("rejects an update on a missing table with NOT_FOUND", async () => {
    await expectError(
      admin.updateTable({
        table: { name: tableName("upd-missing"), deletionProtection: true },
        updateMask: { paths: ["deletion_protection"] },
      }),
      NOT_FOUND,
    );
  });

  it("rejects an unsupported mask path with UNIMPLEMENTED", async () => {
    const name = await makeTable("upd-bad-mask");
    await expectError(
      admin.updateTable({
        table: { name },
        updateMask: { paths: ["bogus_path"] },
      }),
      UNIMPLEMENTED,
    );
    await expectError(
      admin.updateTable({
        table: { name },
        updateMask: { paths: ["column_families"] },
      }),
      UNIMPLEMENTED,
    );
  });

  it("rejects an empty update mask with INVALID_ARGUMENT", async () => {
    const name = await makeTable("upd-empty-mask");
    await expectError(
      admin.updateTable({
        table: { name },
        updateMask: { paths: [] },
      }),
      INVALID_ARGUMENT,
    );
  });

  it("sets a change_stream_config retention period", async () => {
    const name = await makeTable("upd-retention");
    const [op] = await admin.updateTable({
      table: {
        name,
        changeStreamConfig: { retentionPeriod: { seconds: 3600, nanos: 0 } },
      },
      updateMask: { paths: ["change_stream_config.retention_period"] },
    });
    expect(op.done).toBe(true);
    expect(Number(op.result?.changeStreamConfig?.retentionPeriod?.seconds)).toBe(3600);

    const [fetched] = await admin.getTable({ name });
    expect(Number(fetched.changeStreamConfig?.retentionPeriod?.seconds)).toBe(3600);
  });

  it("sets, reads and removes the row_key_schema", async () => {
    const name = await makeTable("upd-schema");
    const schema = {
      fields: [{ fieldName: "uid", type: { bytesType: {} } }],
    };

    const [op] = await admin.updateTable({
      table: { name, rowKeySchema: schema },
      updateMask: { paths: ["row_key_schema"] },
    });
    expect(op.done).toBe(true);
    expect(op.result?.rowKeySchema?.fields?.[0]?.fieldName).toBe("uid");

    const [fetched] = await admin.getTable({ name });
    expect(fetched.rowKeySchema?.fields?.[0]?.fieldName).toBe("uid");

    await expectError(
      admin.updateTable({
        table: { name },
        updateMask: { paths: ["row_key_schema"] },
      }),
      INVALID_ARGUMENT,
    );

    const [op2] = await admin.updateTable({
      table: { name },
      updateMask: { paths: ["row_key_schema"] },
      ignoreWarnings: true,
    });
    expect(op2.done).toBe(true);
    expect(op2.result?.rowKeySchema ?? null).toBeNull();

    const [fetched2] = await admin.getTable({ name });
    expect(fetched2.rowKeySchema ?? null).toBeNull();
  });
});

describe("Consistency tokens", () => {
  it("generates and checks tokens, rejects empty and missing-table", async () => {
    const name = await makeTable("tok-life");

    const [tokenResp] = await admin.generateConsistencyToken({ name });
    expect(tokenResp.consistencyToken).toBeTruthy();

    const token = tokenResp.consistencyToken ?? "";
    const [okStd] = await admin.checkConsistency({
      name,
      consistencyToken: token,
      standardReadRemoteWrites: {},
    });
    expect(okStd.consistent).toBe(true);

    const [okBoost] = await admin.checkConsistency({
      name,
      consistencyToken: token,
      dataBoostReadLocalWrites: {},
    });
    expect(okBoost.consistent).toBe(true);

    await expectError(
      admin.checkConsistency({
        name,
        consistencyToken: "",
        standardReadRemoteWrites: {},
      }),
      INVALID_ARGUMENT,
    );

    const missing = tableName("tok-missing");
    await expectError(admin.generateConsistencyToken({ name: missing }), NOT_FOUND);
    await expectError(
      admin.checkConsistency({ name: missing, consistencyToken: "cst-1" }),
      NOT_FOUND,
    );
  });
});

describe("Backups", () => {
  it("creates and gets a backup with non-zero size", async () => {
    const name = await makeTable("bkp-get");
    await setCell("bkp-get", "size-row");

    const op = await createBackup("cluster-backup", "bk-1", name);
    expect(op.done).toBe(true);

    const md = op.metadata;
    expect(md?.name).toBe(backupName("cluster-backup", "bk-1"));
    expect(md?.sourceTable).toBe(name);
    expect(tsSeconds(md?.startTime)).toBeGreaterThan(0);
    expect(tsSeconds(md?.endTime)).toBeGreaterThan(0);

    const backup = await getBackupProto(backupName("cluster-backup", "bk-1"));
    expect(backup.name).toBe(backupName("cluster-backup", "bk-1"));
    expect(backup.sourceTable).toBe(name);
    expect(backup.state).toBe("READY");
    expect(Number(backup.sizeBytes)).toBe(1);
    expect(tsSeconds(backup.expireTime)).toBeGreaterThan(Date.now() / 1000 + 40 * 3600);
  });

  it("rejects an expire time in the past", async () => {
    const name = await makeTable("bkp-past");
    await expectError(createBackup("cluster-backup", "past-1", name, -1), INVALID_ARGUMENT);
  });

  it("updates expire_time and rejects out-of-range values", async () => {
    const name = await makeTable("bkp-expire");
    await createBackup("cluster-backup", "bk-expire", name);

    const newExpire = expireTs(72);
    const [updated] = await admin.updateBackup({
      backup: {
        name: backupName("cluster-backup", "bk-expire"),
        expireTime: newExpire,
      },
      updateMask: { paths: ["expire_time"] },
    });
    expect(tsSeconds(updated.expireTime)).toBe(newExpire.seconds);

    const backup = await getBackupProto(backupName("cluster-backup", "bk-expire"));
    expect(tsSeconds(backup.expireTime)).toBe(newExpire.seconds);

    await expectError(
      admin.updateBackup({
        backup: {
          name: backupName("cluster-backup", "bk-expire"),
          expireTime: expireTs(-1),
        },
        updateMask: { paths: ["expire_time"] },
      }),
      INVALID_ARGUMENT,
    );
  });

  it("sets hot_to_standard_time on a HOT backup", async () => {
    const name = await makeTable("bkp-hot-ok");
    await createBackup("cluster-backup", "bk-hot-ok", name, 48, "HOT");

    const hotToStandard = expireTs(24);
    const [updated] = await admin.updateBackup({
      backup: {
        name: backupName("cluster-backup", "bk-hot-ok"),
        hotToStandardTime: hotToStandard,
      },
      updateMask: { paths: ["hot_to_standard_time"] },
    });
    expect(tsSeconds(updated.hotToStandardTime)).toBe(hotToStandard.seconds);

    const backup = await getBackupProto(backupName("cluster-backup", "bk-hot-ok"));
    expect(tsSeconds(backup.hotToStandardTime)).toBe(hotToStandard.seconds);
  });

  it("rejects hot_to_standard_time on a STANDARD backup", async () => {
    const name = await makeTable("bkp-hot-std");
    await createBackup("cluster-backup", "bk-hot-std", name);

    await expectError(
      admin.updateBackup({
        backup: {
          name: backupName("cluster-backup", "bk-hot-std"),
          hotToStandardTime: expireTs(0),
        },
        updateMask: { paths: ["hot_to_standard_time"] },
      }),
      FAILED_PRECONDITION,
    );
  });

  it("copies a backup, rejecting taken destinations and copied sources", async () => {
    const sourceName = await makeTable("bkp-copy");
    const src = await createBackup("cluster-copy-src", "src-copy", sourceName);

    const [op] = await admin.copyBackup({
      parent: clusterParent("cluster-copy-dst"),
      backupId: "dst-copy",
      sourceBackup: src.result?.name ?? "",
      expireTime: expireTs(48),
    });
    expect(op.done).toBe(true);
    expect(op.metadata?.name).toBe(backupName("cluster-copy-dst", "dst-copy"));
    expect(op.metadata?.sourceBackupInfo?.backup).toBe(src.result?.name);

    await expectError(
      admin.copyBackup({
        parent: clusterParent("cluster-copy-dst"),
        backupId: "dst-copy",
        sourceBackup: src.result?.name ?? "",
        expireTime: expireTs(48),
      }),
      ALREADY_EXISTS,
    );

    await expectError(
      admin.copyBackup({
        parent: clusterParent("cluster-copy-dst"),
        backupId: "dst-copy-2",
        sourceBackup: backupName("cluster-copy-dst", "dst-copy"),
        expireTime: expireTs(48),
      }),
      FAILED_PRECONDITION,
    );

    await expectError(
      admin.copyBackup({
        parent: clusterParent("cluster-copy-dst"),
        backupId: "dst-missing",
        sourceBackup: backupName("cluster-copy-dst", "nope-missing"),
        expireTime: expireTs(48),
      }),
      NOT_FOUND,
    );

    await expectError(
      admin.copyBackup({
        parent: clusterParent("cluster-copy-dst"),
        backupId: "dst-range",
        sourceBackup: src.result?.name ?? "",
        expireTime: expireTs(-1),
      }),
      INVALID_ARGUMENT,
    );

    await expectError(
      admin.copyBackup({
        parent: clusterParent("cluster-copy-dst"),
        backupId: "dst-range-2",
        sourceBackup: src.result?.name ?? "",
        expireTime: expireTs(31 * 24),
      }),
      INVALID_ARGUMENT,
    );
  });

  it("lists backups in name order with nextPageToken pagination", async () => {
    const listParent = clusterParent("cluster-list");
    const sourceTable = await makeTable("bkp-list");
    for (const id of ["bk-a", "bk-b"]) {
      await createBackup("cluster-list", id, sourceTable);
    }

    const [page1, nextPageRequest, raw1] = await admin.listBackups(
      { parent: listParent, pageSize: 1 },
      { autoPaginate: false },
    );
    expect(page1.map((b) => b.name?.split("/").pop())).toEqual(["bk-a"]);
    expect(nextPageRequest).toBeTruthy();
    expect(raw1?.nextPageToken).toBeTruthy();

    const [page2] = await admin.listBackups(nextPageRequest as never, { autoPaginate: false });
    const ids = [...page1, ...page2].map((b) => b.name?.split("/").pop());
    expect(ids).toEqual(["bk-a", "bk-b"]);
    expect([...ids].sort()).toEqual(ids);
  });

  it("rejects a delete for a missing backup", async () => {
    await expectError(
      admin.deleteBackup({ name: backupName("cluster-backup", "nope-missing") }),
      NOT_FOUND,
    );
  });
});

describe("RestoreTable", () => {
  it("restores a table with families and rows", async () => {
    await makeTable("restore-src");
    await setCell("restore-src", "row1");

    const op = await createBackup("cluster-restore", "bk-restore", tableName("restore-src"));
    expect(op.done).toBe(true);

    const sourceBackupName = op.result?.name ?? "";

    const [rop] = await admin.restoreTable({
      parent: INSTANCE,
      tableId: "restored-src",
      backup: sourceBackupName,
    });
    expect(rop.done).toBe(true);
    expect(rop.metadata?.name).toBe(tableName("restored-src"));
    expect(["BACKUP", 1]).toContain(rop.metadata?.sourceType);

    const [restored] = await admin.getTable({ name: tableName("restored-src") });
    expect(restored.restoreInfo?.sourceType).toBe("BACKUP");
    expect(restored.restoreInfo?.backupInfo?.backup).toBe(sourceBackupName);

    const value = await readCellValue("restored-src", "row1");
    expect(value).toBe("v");
  });

  it("rejects an existing target with FAILED_PRECONDITION", async () => {
    await makeTable("restore-target");
    const op = await createBackup("cluster-restore", "bk-restore-existing", tableName("restore-target"));

    await expectError(
      admin.restoreTable({
        parent: INSTANCE,
        tableId: "restore-target",
        backup: op.result?.name ?? "",
      }),
      FAILED_PRECONDITION,
    );
  });

  it("rejects a missing source backup with NOT_FOUND", async () => {
    await makeTable("restore-missing");
    await expectError(
      admin.restoreTable({
        parent: INSTANCE,
        tableId: "restored-missing",
        backup: backupName("cluster-restore", "nope-missing"),
      }),
      NOT_FOUND,
    );
  });
});

describe("Deletion protection", () => {
  it("blocks delete and family drop while protection is set", async () => {
    const name = await makeTable("dp-delete");

    await admin.updateTable({
      table: { name, deletionProtection: true },
      updateMask: { paths: ["deletion_protection"] },
    });

    await expectError(admin.deleteTable({ name }), FAILED_PRECONDITION);

    // family create is allowed even with protection
    const [created] = await admin.modifyColumnFamilies({
      name,
      modifications: [{ id: "cf2", create: {} }],
    });
    expect(created.name).toBe(name);
    expect(Object.keys(created.columnFamilies ?? {})).toContain("cf2");

    // family drop is blocked by protection
    await expectError(
      admin.modifyColumnFamilies({
        name,
        modifications: [{ id: "cf2", drop: true }],
      }),
      FAILED_PRECONDITION,
    );

    // unprotect: family drop and delete succeed
    await admin.updateTable({
      table: { name, deletionProtection: false },
      updateMask: { paths: ["deletion_protection"] },
    });

    const [dropped] = await admin.modifyColumnFamilies({
      name,
      modifications: [{ id: "cf2", drop: true }],
    });
    expect(Object.keys(dropped.columnFamilies ?? {})).not.toContain("cf2");

    await admin.deleteTable({ name });

    await expectError(admin.getTable({ name }), NOT_FOUND);
  });
});

// ---- IAM policy ------------------------------------------------------------

function etagLength(etag: unknown): number {
  if (!etag) return 0;
  if (typeof etag === "string") return etag.length;
  if (etag instanceof Uint8Array) return etag.length;
  return String(etag).length;
}

const IAM_ROLE = "roles/bigtable.viewer";
const IAM_MEMBER = "user:iam-policy@example.com";

async function roundTripIamPolicy(resource: string): Promise<void> {
  const [returned] = await admin.setIamPolicy({
    resource,
    policy: { bindings: [{ role: IAM_ROLE, members: [IAM_MEMBER] }] },
  });
  expect(returned.bindings?.[0]?.role).toBe(IAM_ROLE);
  expect(returned.bindings?.[0]?.members ?? []).toEqual([IAM_MEMBER]);

  const [got] = await admin.getIamPolicy({ resource });
  expect(got.bindings?.[0]?.role).toBe(IAM_ROLE);
  expect(got.bindings?.[0]?.members ?? []).toEqual([IAM_MEMBER]);
}

describe("IAM policy", () => {
  it("returns version 1, no bindings and an etag for a fresh table and a fresh backup", async () => {
    const name = await makeTable("iam-fresh-table");
    const [tablePolicy] = await admin.getIamPolicy({ resource: name });
    expect(tablePolicy.version).toBe(1);
    expect(tablePolicy.bindings ?? []).toHaveLength(0);
    expect(etagLength(tablePolicy.etag)).toBeGreaterThan(0);

    await makeTable("iam-fresh-backup");
    await createBackup("cluster-iam-fresh", "bk-fresh", tableName("iam-fresh-backup"));
    const bname = backupName("cluster-iam-fresh", "bk-fresh");
    const [backupPolicy] = await admin.getIamPolicy({ resource: bname });
    expect(backupPolicy.version).toBe(1);
    expect(backupPolicy.bindings ?? []).toHaveLength(0);
    expect(etagLength(backupPolicy.etag)).toBeGreaterThan(0);
  });

  it("round-trips a binding on a table and a backup", async () => {
    const name = await makeTable("iam-roundtrip");
    await roundTripIamPolicy(name);

    await makeTable("iam-roundtrip-backup");
    await createBackup("cluster-iam-roundtrip", "bk-roundtrip", tableName("iam-roundtrip-backup"));
    await roundTripIamPolicy(backupName("cluster-iam-roundtrip", "bk-roundtrip"));
  });

  it("round-trips a binding condition", async () => {
    const name = await makeTable("iam-cond");
    const expr = 'request.time < timestamp("2027-01-01T00:00:00Z")';

    await admin.setIamPolicy({
      resource: name,
      policy: {
        bindings: [{ role: IAM_ROLE, members: [IAM_MEMBER], condition: { expression: expr } }],
      },
    });

    const [got] = await admin.getIamPolicy({ resource: name });
    expect(got.bindings?.[0]?.condition?.expression).toBe(expr);
  });

  it("returns the requested permissions exactly on a table and a backup", async () => {
    const perms = ["bigtable.tables.readRows", "bigtable.tables.get"];

    const name = await makeTable("iam-perms");
    const [resp1] = await admin.testIamPermissions({ resource: name, permissions: perms });
    expect(resp1.permissions ?? []).toEqual(perms);

    await makeTable("iam-perms-backup");
    await createBackup("cluster-iam-perms", "bk-perms", tableName("iam-perms-backup"));
    const [resp2] = await admin.testIamPermissions({
      resource: backupName("cluster-iam-perms", "bk-perms"),
      permissions: perms,
    });
    expect(resp2.permissions ?? []).toEqual(perms);
  });

  it("returns NOT_FOUND for a missing table and a missing backup", async () => {
    await expectError(
      admin.getIamPolicy({ resource: tableName("iam-missing") }),
      NOT_FOUND,
    );
    await expectError(
      admin.setIamPolicy({
        resource: tableName("iam-missing"),
        policy: { bindings: [{ role: IAM_ROLE, members: [IAM_MEMBER] }] },
      }),
      NOT_FOUND,
    );
    await expectError(
      admin.testIamPermissions({
        resource: tableName("iam-missing"),
        permissions: ["bigtable.tables.get"],
      }),
      NOT_FOUND,
    );

    const missingBackup = backupName("cluster-iam-missing", "nope-missing");
    await expectError(admin.getIamPolicy({ resource: missingBackup }), NOT_FOUND);
    await expectError(
      admin.setIamPolicy({
        resource: missingBackup,
        policy: { bindings: [{ role: IAM_ROLE, members: [IAM_MEMBER] }] },
      }),
      NOT_FOUND,
    );
    await expectError(
      admin.testIamPermissions({ resource: missingBackup, permissions: ["bigtable.tables.get"] }),
      NOT_FOUND,
    );
  });

  it("resets the policy when a backup is deleted and recreated", async () => {
    const name = await makeTable("iam-del-src");
    await createBackup("cluster-iam-del", "bk-del", name);
    const bname = backupName("cluster-iam-del", "bk-del");

    await admin.setIamPolicy({
      resource: bname,
      policy: { bindings: [{ role: IAM_ROLE, members: [IAM_MEMBER] }] },
    });
    await admin.deleteBackup({ name: bname });

    await createBackup("cluster-iam-del", "bk-del", name);
    const [fresh] = await admin.getIamPolicy({ resource: bname });
    expect(fresh.bindings ?? []).toHaveLength(0);
  });
});
