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
