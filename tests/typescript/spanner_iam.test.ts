import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { Spanner } from "@google-cloud/spanner";

// Mirrors the harness setup in bigtable_admin.spec.ts: GCP_LOCAL_HOST from
// setup.ts, METADATA_SERVER_DETECTION=none, SPANNER_EMULATOR_HOST=host.
const PROJECT = "local-project";
const PARENT = `projects/${PROJECT}/instances/test`;

const NOT_FOUND = 5;
const INVALID_ARGUMENT = 3;

const IAM_ROLE = "roles/spanner.databaseAdmin";
const IAM_MEMBER = "user:iam-test@example.com";

let spanner: Spanner;
let admin: ReturnType<Spanner["getDatabaseAdminClient"]>;

beforeAll(() => {
  process.env.METADATA_SERVER_DETECTION = "none";
  const host = process.env.GCP_LOCAL_HOST;
  if (!host) throw new Error("GCP_LOCAL_HOST not set");
  process.env.SPANNER_EMULATOR_HOST = host;
  spanner = new Spanner({ projectId: PROJECT });
  admin = spanner.getDatabaseAdminClient();
});

afterAll(async () => {
  await spanner.close();
});

async function createDatabase(dbId: string): Promise<string> {
  const [op] = await admin.createDatabase({
    parent: PARENT,
    createStatement: `CREATE DATABASE \`${dbId}\``,
  });
  await op.promise();
  return `${PARENT}/databases/${dbId}`;
}

async function expectCode(p: Promise<unknown>, code: number): Promise<void> {
  await expect(p).rejects.toMatchObject({ code });
}

function etagLength(etag: unknown): number {
  if (!etag) return 0;
  if (typeof etag === "string") return etag.length;
  if (etag instanceof Uint8Array) return etag.length;
  return String(etag).length;
}

describe("Spanner IAM policy", () => {
  it("returns version 1, no bindings and an etag for a fresh database", async () => {
    const db = await createDatabase("ts-iam-fresh");
    const [policy] = await admin.getIamPolicy({ resource: db });
    expect(policy.version).toBe(1);
    expect(policy.bindings ?? []).toHaveLength(0);
    expect(etagLength(policy.etag)).toBeGreaterThan(0);
  });

  it("round-trips a binding and changes the etag", async () => {
    const db = await createDatabase("ts-iam-roundtrip");
    const [fresh] = await admin.getIamPolicy({ resource: db });

    const [returned] = await admin.setIamPolicy({
      resource: db,
      policy: { bindings: [{ role: IAM_ROLE, members: [IAM_MEMBER] }], version: 1 },
    });
    expect(returned.bindings?.[0]?.role).toBe(IAM_ROLE);
    expect(returned.bindings?.[0]?.members ?? []).toEqual([IAM_MEMBER]);
    expect(etagLength(returned.etag)).toBeGreaterThan(0);
    expect(String(returned.etag)).not.toBe(String(fresh.etag));

    const [got] = await admin.getIamPolicy({ resource: db });
    expect(got.bindings?.[0]?.role).toBe(IAM_ROLE);
    expect(got.bindings?.[0]?.members ?? []).toEqual([IAM_MEMBER]);
    expect(String(got.etag)).toBe(String(returned.etag));
  });

  it("echoes permissions in testIamPermissions", async () => {
    const db = await createDatabase("ts-iam-perms");
    const perms = ["spanner.databases.get", "spanner.databases.list"];
    await admin.setIamPolicy({
      resource: db,
      policy: { bindings: [{ role: IAM_ROLE, members: [IAM_MEMBER] }], version: 1 },
    });
    const [resp] = await admin.testIamPermissions({ resource: db, permissions: perms });
    expect(resp.permissions ?? []).toEqual(perms);
  });

  it("drops the policy along with the database", async () => {
    let db = await createDatabase("ts-iam-drop");
    await admin.setIamPolicy({
      resource: db,
      policy: { bindings: [{ role: IAM_ROLE, members: [IAM_MEMBER] }], version: 1 },
    });

    await admin.dropDatabase({ database: db });
    await expectCode(admin.getIamPolicy({ resource: db }), NOT_FOUND);

    db = await createDatabase("ts-iam-drop");
    const [recreated] = await admin.getIamPolicy({ resource: db });
    expect(recreated.bindings ?? []).toHaveLength(0);
    expect(recreated.version).toBe(1);
  });
});

describe("Spanner IAM error shapes", () => {
  it("returns NOT_FOUND for a missing database", async () => {
    const missing = `${PARENT}/databases/ts-iam-missing`;
    await expectCode(admin.getIamPolicy({ resource: missing }), NOT_FOUND);
    await expectCode(
      admin.setIamPolicy({ resource: missing, policy: { bindings: [{ role: IAM_ROLE, members: [IAM_MEMBER] }], version: 1 } }),
      NOT_FOUND,
    );
    await expectCode(
      admin.testIamPermissions({ resource: missing, permissions: ["spanner.databases.get"] }),
      NOT_FOUND,
    );
  });

  it("returns INVALID_ARGUMENT for malformed resources", async () => {
    for (const resource of [
      "bogus",
      "projects/local-project/instances/test",
    ]) {
      await expectCode(admin.getIamPolicy({ resource }), INVALID_ARGUMENT);
      await expectCode(
        admin.setIamPolicy({ resource, policy: { bindings: [{ role: IAM_ROLE, members: [IAM_MEMBER] }], version: 1 } }),
        INVALID_ARGUMENT,
      );
      await expectCode(
        admin.testIamPermissions({ resource, permissions: ["spanner.databases.get"] }),
        INVALID_ARGUMENT,
      );
    }
  });
});
