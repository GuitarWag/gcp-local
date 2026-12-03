import { google } from "googleapis";
import type { sqladmin_v1beta4 } from "googleapis";
import { afterAll, beforeAll, describe, expect, it } from "vitest";

const PROJECT = "local-project";

function host(): string {
  const h = process.env.GCP_LOCAL_HOST;
  if (!h) throw new Error("GCP_LOCAL_HOST not set");
  return h;
}

type Sqladmin = sqladmin_v1beta4.Sqladmin;

let sqladmin: Sqladmin;

beforeAll(() => {
  sqladmin = google.sqladmin("v1beta4") as Sqladmin;
  // googleapis builds every request URL from the version-level rootUrl
  // (default https://sqladmin.googleapis.com/). Setting it on the shared
  // context redirects every method to the emulator, which serves the
  // same /sql/v1beta4/ prefix.
  sqladmin.context._options.rootUrl = `http://${host()}/`;
});

afterAll(() => {
  delete sqladmin.context._options.rootUrl;
});

interface Op {
  kind?: string;
  name?: string;
  operationType?: string;
  status?: string;
  insertTime?: string;
  startTime?: string;
  endTime?: string;
  targetId?: string;
  targetProject?: string;
  targetLink?: string;
  user?: string;
}

interface Db {
  kind?: string;
  name?: string;
  charset?: string;
  collation?: string;
  project?: string;
  instance?: string;
  selfLink?: string;
}

interface Run {
  kind?: string;
  id?: string;
  instance?: string;
  type?: string;
  status?: string;
  description?: string;
  databaseVersion?: string;
  enqueuedTime?: string;
  windowStartTime?: string;
  startTime?: string;
  endTime?: string;
  selfLink?: string;
}

function opFields(op: Op, type: string, targetId: string) {
  expect(op.kind).toBe("sql#operation");
  expect(op.status).toBe("DONE");
  expect(op.operationType).toBe(type);
  expect(op.name).toMatch(new RegExp(`^projects/${PROJECT}/operations/op-`));
  expect(op.targetId).toBe(targetId);
  expect(op.targetProject).toBe(PROJECT);
  expect(op.targetLink).toContain(targetId);
  expect(op.insertTime).toBeTruthy();
  expect(op.startTime).toBeTruthy();
  expect(op.endTime).toBeTruthy();
  expect(op.user).toBeTruthy();
}

// The backup run id is emulator-assigned and shows up only at the end of
// the operation targetLink; targetId carries the instance name.
function backupIdOf(op: Op): string {
  return (op.targetLink as string).split("/").pop() as string;
}

async function makeInstance(name: string): Promise<void> {
  await sqladmin.instances.insert({
    project: PROJECT,
    requestBody: { name, databaseVersion: "POSTGRES_15" },
  });
}

async function dropInstance(name: string): Promise<void> {
  await sqladmin.instances.delete({ project: PROJECT, instance: name });
}

async function insertDatabase(
  instance: string,
  name: string,
  charset = "UTF8",
  collation = "en_US.utf8",
): Promise<Op> {
  const res = await sqladmin.databases.insert({
    project: PROJECT,
    instance,
    requestBody: { name, charset, collation },
  });
  return res.data as Op;
}

describe("sqladmin databases", () => {
  it("insert returns a CREATE_DATABASE operation and get reads it back", async () => {
    await makeInstance("tsdb");
    const op = await insertDatabase("tsdb", "app-db");
    opFields(op, "CREATE_DATABASE", "app-db");
    expect(op.targetLink).toContain("/databases/app-db");

    const got = await sqladmin.databases.get({
      project: PROJECT,
      instance: "tsdb",
      database: "app-db",
    });
    const db = got.data as Db;
    expect(db.kind).toBe("sql#database");
    expect(db.name).toBe("app-db");
    expect(db.charset).toBe("UTF8");
    expect(db.collation).toBe("en_US.utf8");
    expect(db.project).toBe(PROJECT);
    expect(db.instance).toBe("tsdb");
    expect(db.selfLink).toContain(
      `/sql/v1beta4/projects/${PROJECT}/instances/tsdb/databases/app-db`,
    );
  });

  it("insert without name returns 400", async () => {
    await expect(
      sqladmin.databases.insert({
        project: PROJECT,
        instance: "tsdb",
        requestBody: { charset: "UTF8" },
      }),
    ).rejects.toMatchObject({
      code: 400,
      response: {
        data: { error: { code: 400, message: expect.stringContaining("name") } },
      },
    });
  });

  it("duplicate insert returns 409", async () => {
    await expect(
      sqladmin.databases.insert({
        project: PROJECT,
        instance: "tsdb",
        requestBody: { name: "app-db" },
      }),
    ).rejects.toMatchObject({
      code: 409,
      response: {
        data: {
          error: {
            code: 409,
            message: expect.stringContaining("already exists"),
          },
        },
      },
    });
  });

  it("list returns items sorted by name ascending", async () => {
    await insertDatabase("tsdb", "zeta");
    await insertDatabase("tsdb", "alpha");
    const res = await sqladmin.databases.list({
      project: PROJECT,
      instance: "tsdb",
    });
    expect(res.data.kind).toBe("sql#databasesList");
    const items = res.data.items ?? [];
    expect(items.map((d) => d.name)).toEqual(["alpha", "app-db", "zeta"]);
    for (const d of items) {
      expect(d.kind).toBe("sql#database");
      expect(d.project).toBe(PROJECT);
      expect(d.instance).toBe("tsdb");
    }
  });

  it("list on a fresh instance returns empty items", async () => {
    await makeInstance("tsdb-empty");
    const res = await sqladmin.databases.list({
      project: PROJECT,
      instance: "tsdb-empty",
    });
    expect(res.data.kind).toBe("sql#databasesList");
    expect(res.data.items).toEqual([]);
  });

  it("update replaces charset and collation", async () => {
    await insertDatabase("tsdb", "upd-db", "SQL_ASCII", "C");
    const op = await sqladmin.databases.update({
      project: PROJECT,
      instance: "tsdb",
      database: "upd-db",
      requestBody: { charset: "UTF8", collation: "en_US.utf8" },
    });
    opFields(op.data as Op, "UPDATE_DATABASE", "upd-db");

    const got = await sqladmin.databases.get({
      project: PROJECT,
      instance: "tsdb",
      database: "upd-db",
    });
    expect(got.data.charset).toBe("UTF8");
    expect(got.data.collation).toBe("en_US.utf8");
  });

  it("patch overwrites only the fields the body carries", async () => {
    await insertDatabase("tsdb", "patch-db", "UTF8", "en_US.utf8");
    const op = await sqladmin.databases.patch({
      project: PROJECT,
      instance: "tsdb",
      database: "patch-db",
      requestBody: { charset: "SQL_ASCII" },
    });
    opFields(op.data as Op, "UPDATE_DATABASE", "patch-db");

    const got = await sqladmin.databases.get({
      project: PROJECT,
      instance: "tsdb",
      database: "patch-db",
    });
    expect(got.data.charset).toBe("SQL_ASCII");
    expect(got.data.collation).toBe("en_US.utf8");
  });

  it("update and patch reject unknown databases with 404", async () => {
    await expect(
      sqladmin.databases.update({
        project: PROJECT,
        instance: "tsdb",
        database: "no-such-db",
        requestBody: { charset: "UTF8" },
      }),
    ).rejects.toMatchObject({ code: 404 });
    await expect(
      sqladmin.databases.patch({
        project: PROJECT,
        instance: "tsdb",
        database: "no-such-db",
        requestBody: { charset: "UTF8" },
      }),
    ).rejects.toMatchObject({ code: 404 });
  });

  it("name, project and instance are immutable through update and patch", async () => {
    await insertDatabase("tsdb", "imm-db");
    await sqladmin.databases.update({
      project: PROJECT,
      instance: "tsdb",
      database: "imm-db",
      requestBody: { name: "renamed", project: "other", instance: "other" },
    });
    await sqladmin.databases.patch({
      project: PROJECT,
      instance: "tsdb",
      database: "imm-db",
      requestBody: { name: "renamed2" },
    });
    const got = await sqladmin.databases.get({
      project: PROJECT,
      instance: "tsdb",
      database: "imm-db",
    });
    expect(got.data.name).toBe("imm-db");
    expect(got.data.project).toBe(PROJECT);
    expect(got.data.instance).toBe("tsdb");
  });

  it("delete returns a DELETE_DATABASE operation, get then 404s, name is reusable", async () => {
    await insertDatabase("tsdb", "gone-db");
    const op = await sqladmin.databases.delete({
      project: PROJECT,
      instance: "tsdb",
      database: "gone-db",
    });
    opFields(op.data as Op, "DELETE_DATABASE", "gone-db");

    await expect(
      sqladmin.databases.get({
        project: PROJECT,
        instance: "tsdb",
        database: "gone-db",
      }),
    ).rejects.toMatchObject({ code: 404 });

    const list = await sqladmin.databases.list({
      project: PROJECT,
      instance: "tsdb",
    });
    expect((list.data.items ?? []).map((d) => d.name)).not.toContain("gone-db");

    const again = await insertDatabase("tsdb", "gone-db");
    opFields(again, "CREATE_DATABASE", "gone-db");
  });

  it("every databases call on an unknown instance returns 404", async () => {
    await expect(
      sqladmin.databases.insert({
        project: PROJECT,
        instance: "no-such",
        requestBody: { name: "db" },
      }),
    ).rejects.toMatchObject({ code: 404 });
    await expect(
      sqladmin.databases.get({
        project: PROJECT,
        instance: "no-such",
        database: "db",
      }),
    ).rejects.toMatchObject({ code: 404 });
    await expect(
      sqladmin.databases.list({ project: PROJECT, instance: "no-such" }),
    ).rejects.toMatchObject({ code: 404 });
    await expect(
      sqladmin.databases.update({
        project: PROJECT,
        instance: "no-such",
        database: "db",
        requestBody: { charset: "UTF8" },
      }),
    ).rejects.toMatchObject({ code: 404 });
    await expect(
      sqladmin.databases.patch({
        project: PROJECT,
        instance: "no-such",
        database: "db",
        requestBody: { charset: "UTF8" },
      }),
    ).rejects.toMatchObject({ code: 404 });
    await expect(
      sqladmin.databases.delete({
        project: PROJECT,
        instance: "no-such",
        database: "db",
      }),
    ).rejects.toMatchObject({ code: 404 });
  });
});

describe("sqladmin backupRuns", () => {
  it("insert returns a BACKUP_VOLUME operation with an emulator-assigned id", async () => {
    await makeInstance("tsbak");
    const op = (await sqladmin.backupRuns.insert({
      project: PROJECT,
      instance: "tsbak",
      requestBody: { description: "first" },
    })).data as Op;
    opFields(op, "BACKUP_VOLUME", "tsbak");
  });

  it("get returns a SUCCESSFUL BackupRun without a project field", async () => {
    const op = (await sqladmin.backupRuns.insert({
      project: PROJECT,
      instance: "tsbak",
      requestBody: { description: "with version", databaseVersion: "POSTGRES_15" },
    })).data as Op;
    expect(op.operationType).toBe("BACKUP_VOLUME");
    const backupId = backupIdOf(op);
    expect(backupId).not.toBe("tsbak");

    const res = await sqladmin.backupRuns.get({
      project: PROJECT,
      instance: "tsbak",
      id: backupId,
    });
    const run = res.data as Run;
    expect(run.kind).toBe("sql#backupRun");
    expect(run.id).toBe(backupId);
    expect(run.instance).toBe("tsbak");
    expect(run.type).toBe("ON_DEMAND");
    expect(run.status).toBe("SUCCESSFUL");
    expect(run.description).toBe("with version");
    expect(run.databaseVersion).toBe("POSTGRES_15");
    expect(run.enqueuedTime).toBeTruthy();
    expect(run.windowStartTime).toBeTruthy();
    expect(run.startTime).toBeTruthy();
    expect(run.endTime).toBeTruthy();
    expect(run.selfLink).toContain(
      `/sql/v1beta4/projects/${PROJECT}/instances/tsbak/backupRuns/${run.id}`,
    );
    expect((run as Record<string, unknown>).project).toBeUndefined();
  });

  it("a client-supplied id is ignored", async () => {
    const op = (await sqladmin.backupRuns.insert({
      project: PROJECT,
      instance: "tsbak",
      requestBody: { id: "99999" } as Record<string, unknown>,
    })).data as Op;
    const backupId = backupIdOf(op);
    const res = await sqladmin.backupRuns.get({
      project: PROJECT,
      instance: "tsbak",
      id: backupId,
    });
    expect((res.data as Run).id).toBe(backupId);
    expect((res.data as Run).id).not.toBe("99999");
  });

  it("list orders newest first and pages with maxResults and pageToken", async () => {
    await makeInstance("tsbak-page");
    const ids: string[] = [];
    for (let i = 0; i < 3; i++) {
      const op = (await sqladmin.backupRuns.insert({
        project: PROJECT,
        instance: "tsbak-page",
        requestBody: { description: `run-${i}` },
      })).data as Op;
      ids.push(backupIdOf(op));
    }

    const page1 = await sqladmin.backupRuns.list({
      project: PROJECT,
      instance: "tsbak-page",
      maxResults: 2,
    });
    expect(page1.data.kind).toBe("sql#backupRunsList");
    expect(page1.data.items?.map((r) => r.id)).toEqual([ids[2], ids[1]]);
    expect(page1.data.nextPageToken).toBeTruthy();

    const page2 = await sqladmin.backupRuns.list({
      project: PROJECT,
      instance: "tsbak-page",
      maxResults: 2,
      pageToken: page1.data.nextPageToken as string,
    });
    expect(page2.data.items?.map((r) => r.id)).toEqual([ids[0]]);
    expect(page2.data.nextPageToken).toBeUndefined();

    const full = await sqladmin.backupRuns.list({
      project: PROJECT,
      instance: "tsbak-page",
    });
    expect(full.data.nextPageToken).toBeUndefined();
    expect(full.data.items?.map((r) => r.id)).toEqual(ids.slice().reverse());
  });

  it("delete returns a DELETE_BACKUP operation, get then 404s", async () => {
    const op = (await sqladmin.backupRuns.insert({
      project: PROJECT,
      instance: "tsbak",
      requestBody: {},
    })).data as Op;
    const id = backupIdOf(op);
    const del = (await sqladmin.backupRuns.delete({
      project: PROJECT,
      instance: "tsbak",
      id,
    })).data as Op;
    expect(del.kind).toBe("sql#operation");
    expect(del.operationType).toBe("DELETE_BACKUP");
    expect(del.status).toBe("DONE");

    await expect(
      sqladmin.backupRuns.get({ project: PROJECT, instance: "tsbak", id }),
    ).rejects.toMatchObject({ code: 404 });
  });

  it("unknown backup run id on get and delete returns 404", async () => {
    await expect(
      sqladmin.backupRuns.get({
        project: PROJECT,
        instance: "tsbak",
        id: "424242",
      }),
    ).rejects.toMatchObject({ code: 404 });
    await expect(
      sqladmin.backupRuns.delete({
        project: PROJECT,
        instance: "tsbak",
        id: "424242",
      }),
    ).rejects.toMatchObject({ code: 404 });
  });

  it("every backupRuns call on an unknown instance returns 404", async () => {
    await expect(
      sqladmin.backupRuns.insert({
        project: PROJECT,
        instance: "no-such",
        requestBody: {},
      }),
    ).rejects.toMatchObject({ code: 404 });
    await expect(
      sqladmin.backupRuns.list({ project: PROJECT, instance: "no-such" }),
    ).rejects.toMatchObject({ code: 404 });
    await expect(
      sqladmin.backupRuns.get({
        project: PROJECT,
        instance: "no-such",
        id: "1",
      }),
    ).rejects.toMatchObject({ code: 404 });
    await expect(
      sqladmin.backupRuns.delete({
        project: PROJECT,
        instance: "no-such",
        id: "1",
      }),
    ).rejects.toMatchObject({ code: 404 });
  });
});

describe("sqladmin flags", () => {
  it("list returns the static catalog with required fields", async () => {
    const res = await sqladmin.flags.list({});
    expect(res.data.kind).toBe("sql#flagsList");
    const items = res.data.items ?? [];
    const byName = new Map(items.map((f) => [f.name, f]));
    for (const name of [
      "max_connections",
      "autocommit",
      "character_set_server",
      "sql_mode",
      "wait_timeout",
      "standard_conforming_strings",
      "log_min_duration_statement",
    ]) {
      const f = byName.get(name);
      expect(f, `flag ${name} missing`).toBeTruthy();
      expect(f?.kind).toBe("sql#flag");
      expect(["INTEGER", "BOOLEAN", "STRING"]).toContain(f?.type);
      expect(f?.appliesTo?.length).toBeGreaterThan(0);
      expect(typeof f?.requiresRestart).toBe("boolean");
    }
  });

  it("databaseVersion filter keeps only matching appliesTo entries", async () => {
    const res = await sqladmin.flags.list({
      databaseVersion: "POSTGRES_15",
    });
    const names = (res.data.items ?? []).map((f) => f.name);
    expect(names).toContain("autocommit");
    expect(names).toContain("standard_conforming_strings");
    expect(names).toContain("log_min_duration_statement");
    expect(names).not.toContain("max_connections");
    expect(names).not.toContain("character_set_server");
    for (const f of res.data.items ?? []) {
      expect(f.appliesTo).toContain("POSTGRES_15");
    }
  });

  it("an unknown databaseVersion yields empty items", async () => {
    const res = await sqladmin.flags.list({ databaseVersion: "NOSUCH_1" });
    expect(res.data.items).toEqual([]);
  });
});

describe("sqladmin operations", () => {
  it("get resolves the full operation name with the doubled path", async () => {
    await makeInstance("tsops");
    const op = (await sqladmin.databases.insert({
      project: PROJECT,
      instance: "tsops",
      requestBody: { name: "ops-db" },
    })).data as Op;
    expect(op.name).toBeTruthy();

    const got = await sqladmin.operations.get({
      project: PROJECT,
      operation: op.name as string,
    });
    expect(got.data.kind).toBe("sql#operation");
    expect(got.data.name).toBe(op.name);
    expect(got.data.status).toBe("DONE");
    expect(got.data.operationType).toBe("CREATE_DATABASE");
  });

  it("get resolves the bare operation id", async () => {
    const op = (await sqladmin.databases.insert({
      project: PROJECT,
      instance: "tsops",
      requestBody: { name: "ops-db2" },
    })).data as Op;
    const id = (op.name as string).split("/").pop() as string;
    const got = await sqladmin.operations.get({
      project: PROJECT,
      operation: id,
    });
    expect(got.data.name).toBe(op.name);
    expect(got.data.status).toBe("DONE");
  });

  it("unknown operation returns 404", async () => {
    await expect(
      sqladmin.operations.get({
        project: PROJECT,
        operation: "projects/local-project/operations/op-999999",
      }),
    ).rejects.toMatchObject({ code: 404 });
  });

  it("operations stay readable after the instance is deleted", async () => {
    await makeInstance("tsops-gone");
    const op = (await sqladmin.databases.insert({
      project: PROJECT,
      instance: "tsops-gone",
      requestBody: { name: "gone-db" },
    })).data as Op;
    await dropInstance("tsops-gone");
    const got = await sqladmin.operations.get({
      project: PROJECT,
      operation: op.name as string,
    });
    expect(got.data.status).toBe("DONE");
    expect(got.data.targetId).toBe("gone-db");
  });
});

describe("sqladmin cascade", () => {
  it("deleting an instance clears its databases and the name is reusable", async () => {
    await makeInstance("tscascade");
    await insertDatabase("tscascade", "casc-db");
    await dropInstance("tscascade");
    await makeInstance("tscascade");
    const res = await sqladmin.databases.list({
      project: PROJECT,
      instance: "tscascade",
    });
    expect(res.data.items).toEqual([]);
  });
});

// ---------------------------------------------------------------------------
// sqladmin users, ssl certs, tiers and instance lifecycle (#641)
// ---------------------------------------------------------------------------

import { createHash } from "node:crypto";

interface UserRes {
  kind?: string;
  name?: string;
  host?: string;
  project?: string;
  instance?: string;
  databaseRoles?: string[];
  serverRoles?: string[];
  selfLink?: string;
}

interface SslCertRes {
  kind?: string;
  cert?: string;
  certSerialNumber?: string;
  commonName?: string;
  createTime?: string;
  expirationTime?: string;
  instance?: string;
  selfLink?: string;
  sha1Fingerprint?: string;
}

interface SslCertsInsertRes {
  kind?: string;
  clientCert?: { certInfo?: SslCertRes; certPrivateKey?: string };
  serverCaCert?: SslCertRes;
  operation?: Op;
}

interface TierRes {
  kind?: string;
  tier?: string;
  RAM?: string;
  DiskQuota?: string;
  region?: string[];
}

function sha1Hex(s: string): string {
  return createHash("sha1").update(s).digest("hex");
}

// opPoll loads a stored operation by full resource name and asserts it is DONE.
async function opPoll(name: string): Promise<Op> {
  const got = await sqladmin.operations.get({ project: PROJECT, operation: name });
  expect(got.data.status).toBe("DONE");
  return got.data as Op;
}

describe("sqladmin users", () => {
  const INSTANCE = "tsusr";

  beforeAll(async () => {
    await makeInstance(INSTANCE);
  });

  it("insert returns a CREATE_USER operation and get reads the user back", async () => {
    const res = await sqladmin.users.insert({
      project: PROJECT,
      instance: INSTANCE,
      requestBody: { name: "insert-user", host: "h1", password: "pw", databaseRoles: ["db_read"] } as any,
    });
    const op = res.data as Op;
    opFields(op, "CREATE_USER", "insert-user");
    expect(op.targetLink).toContain("/users/insert-user");

    const got = await sqladmin.users.get({ project: PROJECT, instance: INSTANCE, name: "insert-user" });
    const user = got.data as UserRes;
    expect(user.kind).toBe("sql#user");
    expect(user.name).toBe("insert-user");
    expect(user.host).toBe("h1");
    expect(user.project).toBe(PROJECT);
    expect(user.instance).toBe(INSTANCE);
    expect(user.databaseRoles).toEqual(["db_read"]);
    expect(user.serverRoles).toEqual([]);
    expect(user.selfLink).toContain(`/sql/v1beta4/projects/${PROJECT}/instances/${INSTANCE}/users/insert-user`);
    // the password is stored but never returned
    expect((user as { password?: string }).password).toBeUndefined();
  });

  it("insert without a name returns 400", async () => {
    await expect(
      sqladmin.users.insert({
        project: PROJECT,
        instance: INSTANCE,
        requestBody: { password: "pw" },
      }),
    ).rejects.toMatchObject({ code: 400 });
  });

  it("duplicate insert returns 409", async () => {
    await expect(
      sqladmin.users.insert({
        project: PROJECT,
        instance: INSTANCE,
        requestBody: { name: "insert-user", password: "pw" },
      }),
    ).rejects.toMatchObject({ code: 409 });
  });

  it("update with a body-name fallback creates a new user", async () => {
    const res = await sqladmin.users.update({
      project: PROJECT,
      instance: INSTANCE,
      requestBody: { name: "body-user", host: "h1", password: "pw" },
    });
    const op = res.data as Op;
    opFields(op, "UPDATE_USER", "body-user");
    expect(op.targetLink).toContain("/users/body-user");

    const got = await sqladmin.users.get({ project: PROJECT, instance: INSTANCE, name: "body-user" });
    const user = got.data as UserRes;
    expect(user.name).toBe("body-user");
    expect(user.host).toBe("h1");
  });

  it("update reads roles from query params and keeps existing roles unless revoked", async () => {
    await sqladmin.users.insert({
      project: PROJECT,
      instance: INSTANCE,
      requestBody: { name: "role-user", password: "pw", databaseRoles: ["db_read"] } as any,
    });
    const add = await sqladmin.users.update({
      project: PROJECT,
      instance: INSTANCE,
      name: "role-user",
      databaseRoles: ["db_write", "db_admin"],
      requestBody: {},
    } as never);
    opFields(add.data as Op, "UPDATE_USER", "role-user");
    let got = await sqladmin.users.get({ project: PROJECT, instance: INSTANCE, name: "role-user" });
    expect((got.data as UserRes).databaseRoles).toEqual(["db_read", "db_write", "db_admin"]);

    const revoke = await sqladmin.users.update({
      project: PROJECT,
      instance: INSTANCE,
      name: "role-user",
      databaseRoles: ["db_only"],
      revokeExistingRoles: true,
      requestBody: {},
    } as never);
    opFields(revoke.data as Op, "UPDATE_USER", "role-user");
    got = await sqladmin.users.get({ project: PROJECT, instance: INSTANCE, name: "role-user" });
    expect((got.data as UserRes).databaseRoles).toEqual(["db_only"]);

    const serverRoles = await sqladmin.users.update({
      project: PROJECT,
      instance: INSTANCE,
      name: "role-user",
      serverRoles: ["server_admin"],
      requestBody: {},
    } as never);
    opFields(serverRoles.data as Op, "UPDATE_USER", "role-user");
    got = await sqladmin.users.get({ project: PROJECT, instance: INSTANCE, name: "role-user" });
    expect((got.data as UserRes).serverRoles).toEqual(["server_admin"]);
  });

  it("host is immutable: an update with a different host returns 400", async () => {
    await sqladmin.users.insert({
      project: PROJECT,
      instance: INSTANCE,
      requestBody: { name: "imm-user", host: "h1", password: "pw" },
    });
    await expect(
      sqladmin.users.update({
        project: PROJECT,
        instance: INSTANCE,
        name: "imm-user",
        host: "h2",
        requestBody: {},
      }),
    ).rejects.toMatchObject({ code: 400 });
  });

  it("delete removes the user; get then 404s and the name is reusable", async () => {
    await sqladmin.users.insert({
      project: PROJECT,
      instance: INSTANCE,
      requestBody: { name: "del-user", host: "h1", password: "pw" },
    });
    const res = await sqladmin.users.delete({
      project: PROJECT,
      instance: INSTANCE,
      name: "del-user",
    });
    opFields(res.data as Op, "DELETE_USER", "del-user");

    await expect(
      sqladmin.users.get({ project: PROJECT, instance: INSTANCE, name: "del-user" }),
    ).rejects.toMatchObject({ code: 404 });

    const again = await sqladmin.users.insert({
      project: PROJECT,
      instance: INSTANCE,
      requestBody: { name: "del-user", host: "h1", password: "pw" },
    });
    opFields(again.data as Op, "CREATE_USER", "del-user");
  });

  it("delete of an unknown user returns 404", async () => {
    await expect(
      sqladmin.users.delete({
        project: PROJECT,
        instance: INSTANCE,
        name: "no-such-user",
      }),
    ).rejects.toMatchObject({ code: 404 });
  });

  it("list returns items sorted by name ascending", async () => {
    for (const name of ["zeta", "alpha", "mid"]) {
      await sqladmin.users.insert({
        project: PROJECT,
        instance: INSTANCE,
        requestBody: { name, host: "h1", password: "pw" },
      });
    }
    const res = await sqladmin.users.list({ project: PROJECT, instance: INSTANCE });
    expect(res.data.kind).toBe("sql#usersList");
    const names = (res.data.items ?? []).map((u) => (u as { name?: string }).name);
    expect(names).toEqual([...names].sort());
    for (const name of ["alpha", "mid", "zeta"]) {
      expect(names).toContain(name);
    }
  });

  it("list on a fresh instance returns empty items", async () => {
    await makeInstance("tsusr-empty");
    const res = await sqladmin.users.list({ project: PROJECT, instance: "tsusr-empty" });
    expect(res.data.kind).toBe("sql#usersList");
    expect(res.data.items).toEqual([]);
  });

  it("every users call on an unknown instance returns 404", async () => {
    await expect(
      sqladmin.users.insert({
        project: PROJECT,
        instance: "no-such",
        requestBody: { name: "db" },
      }),
    ).rejects.toMatchObject({ code: 404 });
    await expect(
      sqladmin.users.get({ project: PROJECT, instance: "no-such", name: "db" }),
    ).rejects.toMatchObject({ code: 404 });
    await expect(
      sqladmin.users.list({ project: PROJECT, instance: "no-such" }),
    ).rejects.toMatchObject({ code: 404 });
    await expect(
      sqladmin.users.update({
        project: PROJECT,
        instance: "no-such",
        name: "db",
        requestBody: {},
      }),
    ).rejects.toMatchObject({ code: 404 });
    await expect(
      sqladmin.users.delete({ project: PROJECT, instance: "no-such", name: "db" }),
    ).rejects.toMatchObject({ code: 404 });
  });
});

describe("sqladmin sslCerts", () => {
  const INSTANCE = "tsslc";

  beforeAll(async () => {
    await makeInstance(INSTANCE);
  });

  it("insert returns a clientCert whose fingerprint matches the cert PEM", async () => {
    const res = await sqladmin.sslCerts.insert({
      project: PROJECT,
      instance: INSTANCE,
      requestBody: { commonName: "cert-a" },
    });
    const body = res.data as unknown as SslCertsInsertRes;
    expect(body.kind).toBe("sql#sslCertsInsert");
    const certInfo = body.clientCert?.certInfo;
    expect(certInfo?.kind).toBe("sql#sslCert");
    expect(certInfo?.commonName).toBe("cert-a");
    expect(certInfo?.instance).toBe(INSTANCE);
    expect(certInfo?.createTime).toBeTruthy();
    expect(certInfo?.expirationTime).toBeTruthy();
    expect(certInfo?.cert).toBeTruthy();
    expect(certInfo?.sha1Fingerprint).toBe(sha1Hex(certInfo!.cert as string));
    expect(certInfo?.certSerialNumber).toBeTruthy();
    expect(certInfo?.selfLink).toContain(`/sslCerts/${certInfo?.sha1Fingerprint}`);
    expect(body.serverCaCert?.kind).toBe("sql#sslCert");
    expect(body.serverCaCert?.commonName).toBe("sql-server-ca");
    expect(body.operation?.kind).toBe("sql#operation");
    expect(body.operation?.status).toBe("DONE");
    expect(body.operation?.operationType).toBe("SQL_OPERATION_TYPE_UNSPECIFIED");
    expect(body.operation?.targetId).toBe(certInfo?.sha1Fingerprint);
    expect(body.clientCert?.certPrivateKey).toBeTruthy();
  });

  it("insert without commonName returns 400", async () => {
    await expect(
      sqladmin.sslCerts.insert({
        project: PROJECT,
        instance: INSTANCE,
        requestBody: {},
      }),
    ).rejects.toMatchObject({ code: 400 });
  });

  it("get returns the stored cert; delete then get 404s", async () => {
    const inserted = await sqladmin.sslCerts.insert({
      project: PROJECT,
      instance: INSTANCE,
      requestBody: { commonName: "cert-b" },
    });
    const fingerprint = (inserted.data as unknown as SslCertsInsertRes).clientCert?.certInfo?.sha1Fingerprint as string;

    const got = await sqladmin.sslCerts.get({
      project: PROJECT,
      instance: INSTANCE,
      sha1Fingerprint: fingerprint,
    });
    const cert = got.data as SslCertRes;
    expect(cert.kind).toBe("sql#sslCert");
    expect(cert.sha1Fingerprint).toBe(fingerprint);
    expect(cert.commonName).toBe("cert-b");
    expect(cert.instance).toBe(INSTANCE);

    const deleted = await sqladmin.sslCerts.delete({
      project: PROJECT,
      instance: INSTANCE,
      sha1Fingerprint: fingerprint,
    });
    const op = deleted.data as Op;
    opFields(op, "SQL_OPERATION_TYPE_UNSPECIFIED", fingerprint);
    expect(op.targetLink).toContain(`/sslCerts/${fingerprint}`);

    await expect(
      sqladmin.sslCerts.get({
        project: PROJECT,
        instance: INSTANCE,
        sha1Fingerprint: fingerprint,
      }),
    ).rejects.toMatchObject({ code: 404 });
  });

  it("get of an unknown cert returns 404", async () => {
    await expect(
      sqladmin.sslCerts.get({
        project: PROJECT,
        instance: INSTANCE,
        sha1Fingerprint: "0".repeat(40),
      }),
    ).rejects.toMatchObject({ code: 404 });
  });

  it("list returns items sorted by fingerprint ascending", async () => {
    const insertedA = await sqladmin.sslCerts.insert({
      project: PROJECT,
      instance: INSTANCE,
      requestBody: { commonName: "cert-c" },
    });
    const insertedB = await sqladmin.sslCerts.insert({
      project: PROJECT,
      instance: INSTANCE,
      requestBody: { commonName: "cert-d" },
    });
    const fingerprintA = (insertedA.data as unknown as SslCertsInsertRes).clientCert?.certInfo?.sha1Fingerprint as string;
    const fingerprintB = (insertedB.data as unknown as SslCertsInsertRes).clientCert?.certInfo?.sha1Fingerprint as string;

    const res = await sqladmin.sslCerts.list({ project: PROJECT, instance: INSTANCE });
    expect(res.data.kind).toBe("sql#sslCertsList");
    const fingerprints = (res.data.items ?? []).map((c) => (c as SslCertRes).sha1Fingerprint as string);
    expect(fingerprints).toEqual([...fingerprints].sort());
    expect(fingerprints).toContain(fingerprintA);
    expect(fingerprints).toContain(fingerprintB);
  });

  it("createEphemeral returns a cert that is not persisted", async () => {
    const res = await sqladmin.sslCerts.createEphemeral({
      project: PROJECT,
      instance: INSTANCE,
      requestBody: { access_token: "tok", public_key: "pk" },
    });
    const cert = res.data as SslCertRes;
    expect(cert.kind).toBe("sql#sslCert");
    expect(cert.instance).toBe(INSTANCE);
    expect(cert.commonName).toBeTruthy();
    expect(cert.sha1Fingerprint).toBe(sha1Hex(cert.cert as string));
    const expiry = new Date(cert.expirationTime as string).getTime();
    const create = new Date(cert.createTime as string).getTime();
    expect(expiry - create).toBeGreaterThan(50 * 60 * 1000);
    expect(expiry - create).toBeLessThanOrEqual(65 * 60 * 1000);

    await expect(
      sqladmin.sslCerts.get({
        project: PROJECT,
        instance: INSTANCE,
        sha1Fingerprint: cert.sha1Fingerprint as string,
      }),
    ).rejects.toMatchObject({ code: 404 });
    const list = await sqladmin.sslCerts.list({ project: PROJECT, instance: INSTANCE });
    expect((list.data.items ?? []).map((c) => (c as SslCertRes).sha1Fingerprint)).not.toContain(cert.sha1Fingerprint);
  });

  it("every sslCerts call on an unknown instance returns 404", async () => {
    await expect(
      sqladmin.sslCerts.insert({
        project: PROJECT,
        instance: "no-such",
        requestBody: { commonName: "x" },
      }),
    ).rejects.toMatchObject({ code: 404 });
    await expect(
      sqladmin.sslCerts.get({
        project: PROJECT,
        instance: "no-such",
        sha1Fingerprint: "0".repeat(40),
      }),
    ).rejects.toMatchObject({ code: 404 });
    await expect(
      sqladmin.sslCerts.list({ project: PROJECT, instance: "no-such" }),
    ).rejects.toMatchObject({ code: 404 });
    await expect(
      sqladmin.sslCerts.delete({
        project: PROJECT,
        instance: "no-such",
        sha1Fingerprint: "0".repeat(40),
      }),
    ).rejects.toMatchObject({ code: 404 });
    await expect(
      sqladmin.sslCerts.createEphemeral({
        project: PROJECT,
        instance: "no-such",
        requestBody: { access_token: "t", public_key: "p" },
      }),
    ).rejects.toMatchObject({ code: 404 });
  });
});

describe("sqladmin tiers", () => {
  it("list returns at least 5 well-formed tiers", async () => {
    const res = await sqladmin.tiers.list({ project: PROJECT });
    expect(res.data.kind).toBe("sql#tiersList");
    const items = (res.data.items ?? []) as TierRes[];
    expect(items.length).toBeGreaterThanOrEqual(5);
    for (const tier of items) {
      expect(tier.kind).toBe("sql#tier");
      expect(tier.tier).toBeTruthy();
      expect(Number(tier.RAM)).toBeGreaterThan(0);
      expect(Number(tier.DiskQuota)).toBeGreaterThan(0);
      expect(Array.isArray(tier.region)).toBe(true);
      expect((tier.region as string[]).length).toBeGreaterThan(0);
      for (const region of tier.region as string[]) {
        expect(typeof region).toBe("string");
        expect(region).toBeTruthy();
      }
    }
    const names = items.map((t) => t.tier as string);
    expect(names.some((t) => t.startsWith("shared-micro"))).toBe(true);
    expect(names.some((t) => t.startsWith("db-g1-"))).toBe(true);
    expect(names.some((t) => t.startsWith("db-custom-"))).toBe(true);
  });

  it("wrong verb on the tiers path returns 405", async () => {
    await expect(
      sqladmin.tiers.list({ project: PROJECT }, { method: "POST" }),
    ).rejects.toMatchObject({ code: 405 });
  });
});

describe("sqladmin instance lifecycle", () => {
  const INSTANCE = "tslife";

  beforeAll(async () => {
    await makeInstance(INSTANCE);
  });

  it("restart returns a DONE operation and polls back DONE", async () => {
    const res = await sqladmin.instances.restart({ project: PROJECT, instance: INSTANCE });
    const op = res.data as Op;
    opFields(op, "RESTART", INSTANCE);
    expect(op.targetLink).not.toContain("/users/");
    await opPoll(op.name as string);
  });

  it("failover returns a DONE operation", async () => {
    const res = await sqladmin.instances.failover({
      project: PROJECT,
      instance: INSTANCE,
      requestBody: { failoverContext: { kind: "sql#failoverContext" } },
    });
    const op = res.data as Op;
    opFields(op, "FAILOVER", INSTANCE);
    await opPoll(op.name as string);
  });

  it("promoteReplica returns a DONE operation", async () => {
    const res = await sqladmin.instances.promoteReplica({
      project: PROJECT,
      instance: INSTANCE,
      failover: true,
    });
    const op = res.data as Op;
    opFields(op, "PROMOTE_REPLICA", INSTANCE);
    await opPoll(op.name as string);
  });

  it("startReplica and stopReplica return DONE operations", async () => {
    const start = await sqladmin.instances.startReplica({ project: PROJECT, instance: INSTANCE });
    const startOp = start.data as Op;
    opFields(startOp, "START_REPLICA", INSTANCE);
    await opPoll(startOp.name as string);

    const stop = await sqladmin.instances.stopReplica({ project: PROJECT, instance: INSTANCE });
    const stopOp = stop.data as Op;
    opFields(stopOp, "STOP_REPLICA", INSTANCE);
    await opPoll(stopOp.name as string);
  });

  it("clone returns a DONE operation targeting the destination instance", async () => {
    const res = await sqladmin.instances.clone({
      project: PROJECT,
      instance: INSTANCE,
      requestBody: { cloneContext: { destinationInstanceName: "tslife-dest" } },
    });
    const op = res.data as Op;
    opFields(op, "CLONE", "tslife-dest");
    expect(op.targetLink).toContain("tslife-dest");
    await opPoll(op.name as string);
  });

  it("clone without destinationInstanceName targets the source instance", async () => {
    const res = await sqladmin.instances.clone({
      project: PROJECT,
      instance: INSTANCE,
      requestBody: {},
    });
    const op = res.data as Op;
    opFields(op, "CLONE", INSTANCE);
    await opPoll(op.name as string);
  });

  it("clone of an unknown instance returns 404", async () => {
    await expect(
      sqladmin.instances.clone({
        project: PROJECT,
        instance: "no-such",
        requestBody: { cloneContext: { destinationInstanceName: "dest" } },
      }),
    ).rejects.toMatchObject({ code: 404 });
  });

  it("resetSslConfig removes stored certs and returns a DONE operation", async () => {
    const inserted = await sqladmin.sslCerts.insert({
      project: PROJECT,
      instance: INSTANCE,
      requestBody: { commonName: "cert-reset" },
    });
    const fingerprint = (inserted.data as unknown as SslCertsInsertRes).clientCert?.certInfo?.sha1Fingerprint as string;
    expect(fingerprint).toBeTruthy();

    const res = await sqladmin.instances.resetSslConfig({
      project: PROJECT,
      instance: INSTANCE,
      mode: "ALL",
    } as never);
    const op = res.data as Op;
    opFields(op, "SQL_OPERATION_TYPE_UNSPECIFIED", INSTANCE);
    await opPoll(op.name as string);

    await expect(
      sqladmin.sslCerts.get({ project: PROJECT, instance: INSTANCE, sha1Fingerprint: fingerprint }),
    ).rejects.toMatchObject({ code: 404 });
    const list = await sqladmin.sslCerts.list({ project: PROJECT, instance: INSTANCE });
    expect(list.data.items).toEqual([]);
  });

  it("wrong verb on a lifecycle path returns 405", async () => {
    await expect(
      sqladmin.instances.restart({ project: PROJECT, instance: INSTANCE }, { method: "GET" }),
    ).rejects.toMatchObject({ code: 405 });
  });

  it("operations outlive the instance when the instance is deleted", async () => {
    await makeInstance("tslife-gone");
    const res = await sqladmin.instances.restart({ project: PROJECT, instance: "tslife-gone" });
    const op = res.data as Op;
    await dropInstance("tslife-gone");
    const got = await sqladmin.operations.get({ project: PROJECT, operation: op.name as string });
    expect(got.data.status).toBe("DONE");
  });
});
