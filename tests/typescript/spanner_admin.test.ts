import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { Spanner } from "@google-cloud/spanner";
import type { Database, Instance } from "@google-cloud/spanner";

// Behavioral coverage of the Spanner admin surface through the official
// TypeScript SDK against the emulator. Mirrors tests/go/spanner_admin_test.go.

const PROJECT = "local-project";
const INSTANCE_ID = "ts-admin";
const INSTANCE = `projects/${PROJECT}/instances/${INSTANCE_ID}`;

const NOT_FOUND = 5;
const INVALID_ARGUMENT = 3;
const FAILED_PRECONDITION = 9;

const SONGS_DDL = `CREATE TABLE songs (
  songId INT64 NOT NULL,
  title STRING(1024),
  artist STRING(1024),
  released TIMESTAMP,
  duration INT64,
  playCount INT64,
  rating FLOAT64,
  liked BOOL,
  data BYTES(MAX),
  lyrics NUMERIC
) PRIMARY KEY (songId)`;

let spanner: Spanner;
let instance: Instance;

beforeAll(() => {
  const host = process.env.GCP_LOCAL_HOST;
  if (!host) throw new Error("GCP_LOCAL_HOST not set");
  process.env.METADATA_SERVER_DETECTION = "none";
  process.env.SPANNER_EMULATOR_HOST = host;
  spanner = new Spanner({ projectId: PROJECT });
  instance = spanner.instance(INSTANCE_ID);
});

afterAll(async () => {
  await spanner.close();
});

async function createDatabase(id: string): Promise<Database> {
  const [database, operation] = await instance.createDatabase(id, {
    schema: [SONGS_DDL],
  });
  await operation.promise();
  return database;
}

async function seedSongs(database: Database): Promise<void> {
  await database.run(
    "INSERT INTO songs (songId, title, artist) VALUES (1, 'Song One', 'The Emulators')",
  );
  await database.run(
    "INSERT INTO songs (songId, title, artist) VALUES (2, 'Song Two', 'Second Band')",
  );
}

async function readSongs(
  database: Database,
): Promise<Array<{ id: number; title: string }>> {
  const [rows] = await database.run(
    "SELECT songId, title FROM songs ORDER BY songId",
  );
  return (rows as any[]).map((row) => {
    const cells = new Map<string, any>();
    for (const cell of row) cells.set(cell.name, cell.value);
    return {
      id: Number(cells.get("songId")),
      title: String(cells.get("title")),
    };
  });
}

async function createBackup(id: string, databaseName: string): Promise<string> {
  const backup = instance.backup(id);
  const [, operation] = await backup.create({
    databasePath: databaseName,
    expireTime: Date.now() + 24 * 3600 * 1000,
  });
  await operation.promise();
  return `${INSTANCE}/backups/${id}`;
}

describe("Spanner admin surface", () => {
  it("lists databases sorted by name across pages", async () => {
    await createDatabase("ts-list-b");
    await createDatabase("ts-list-a");

    const names: string[] = [];
    let pageToken: string | undefined;
    for (;;) {
      const [databases, , response] = await instance.getDatabases({
        pageSize: 1,
        pageToken,
        gaxOptions: { autoPaginate: false },
      });
      for (const db of databases ?? []) {
        const name = (db as any).metadata?.name;
        if (name) names.push(name);
      }
      pageToken = (response as any)?.nextPageToken;
      if (!pageToken) break;
    }
    expect(names).toEqual(
      expect.arrayContaining([
        `${INSTANCE}/databases/ts-list-a`,
        `${INSTANCE}/databases/ts-list-b`,
      ]),
    );
    const a = names.indexOf(`${INSTANCE}/databases/ts-list-a`);
    const b = names.indexOf(`${INSTANCE}/databases/ts-list-b`);
    expect(a).toBeGreaterThanOrEqual(0);
    expect(b).toBeGreaterThanOrEqual(0);
    expect(a).toBeLessThan(b);
  });

  it("runs the backup lifecycle: create, get, list filters, delete", async () => {
    const dbName = `${INSTANCE}/databases/ts-backup-db`;
    const database = await createDatabase("ts-backup-db");
    await seedSongs(database);

    const backupName = await createBackup("ts-backup", dbName);

    const backup = instance.backup("ts-backup");
    expect(await backup.getState()).toBe("READY");

    const [metadata] = await backup.getMetadata();
    expect((metadata as any).state).toBe("READY");
    expect((metadata as any).createTime).toBeDefined();
    expect((metadata as any).expireTime).toBeDefined();

    const [backups] = await instance.getBackups({ gaxOptions: { autoPaginate: false } });
    const listed = (backups ?? []).map((b: any) => b.metadata?.name);
    expect(listed).toContain(backupName);

    const [matched] = await instance.getBackups({ filter: "name:ts-backup" });
    expect((matched ?? []).map((b: any) => b.metadata?.name)).toContain(
      backupName,
    );

    const [dbMatched] = await instance.getBackups({
      filter: "database:ts-backup-db",
    });
    expect((dbMatched ?? []).map((b: any) => b.metadata?.name)).toContain(
      backupName,
    );

    const [stateMatched] = await instance.getBackups({ filter: "state:READY" });
    expect((stateMatched ?? []).map((b: any) => b.metadata?.name)).toContain(
      backupName,
    );

    await expect(
      instance.getBackups({ filter: "(name:ts-backup)" }),
    ).rejects.toMatchObject({ code: INVALID_ARGUMENT });

    await backup.delete();
    expect(await backup.exists()).toBe(false);
  });

  it("restores a database and reads the rows back through the data path", async () => {
    const dbName = `${INSTANCE}/databases/ts-restore-db`;
    const database = await createDatabase("ts-restore-db");
    await seedSongs(database);

    const backupName = await createBackup("ts-restore-backup", dbName);

    const restored = instance.database("ts-restored");
    const [, restoreOperation] = await restored.restore(backupName);
    await restoreOperation.promise();

    const [restoredMetadata] = await restored.getMetadata();
    expect((restoredMetadata as any).state).toBe("READY");

    const rows = await readSongs(restored);
    expect(rows).toEqual([
      { id: 1, title: "Song One" },
      { id: 2, title: "Song Two" },
    ]);

    // Restore into the existing target → FAILED_PRECONDITION.
    await expect(
      restored.restore(backupName),
    ).rejects.toMatchObject({ code: FAILED_PRECONDITION });

    // Delete the backup, then restore from it → NOT_FOUND.
    await instance.backup("ts-restore-backup").delete();
    const afterDelete = instance.database("ts-restored-after-delete");
    await expect(afterDelete.restore(backupName)).rejects.toMatchObject({
      code: NOT_FOUND,
    });
  });

  it("lists database operations, each done, and rejects a bad filter", async () => {
    await createDatabase("ts-ops-db");
    const backupName = await createBackup(
      "ts-ops-backup",
      `${INSTANCE}/databases/ts-ops-db`,
    );

    const restored = instance.database("ts-ops-restored");
    const [, restoreOperation] = await restored.restore(backupName);
    await restoreOperation.promise();

    const [operations] = await instance.getDatabaseOperations();
    const mine = (operations ?? []).filter((op: any) =>
      String(op.name ?? "").includes("ts-ops"),
    );
    expect(mine.length).toBeGreaterThanOrEqual(2);
    for (const op of mine) {
      expect(op.done).toBe(true);
    }

    // done:true filter returns exactly these operations.
    const [doneOps] = await instance.getDatabaseOperations({
      filter: "done:true",
    });
    const mineDone = (doneOps ?? []).filter((op: any) =>
      String(op.name ?? "").includes("ts-ops"),
    );
    expect(mineDone.length).toBe(mine.length);

    await expect(
      instance.getDatabaseOperations({ filter: "(done:true)" }),
    ).rejects.toMatchObject({ code: INVALID_ARGUMENT });
  });
});
