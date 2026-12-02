import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { Spanner } from "@google-cloud/spanner";

// Mirrors the harness setup in spanner_iam.test.ts: GCP_LOCAL_HOST from
// setup.ts, METADATA_SERVER_DETECTION=none, SPANNER_EMULATOR_HOST=host.
// Asserts the same behaviour as tests/go/spanner_schedule_test.go and
// tests/python/spanner_schedule_test.py through the official TypeScript SDK.

const PROJECT = "local-project";
const PARENT = `projects/${PROJECT}/instances/test`;

const INVALID_ARGUMENT = 3;
const NOT_FOUND = 5;
const ALREADY_EXISTS = 6;

function dbName(dbId: string): string {
  return `${PARENT}/databases/${dbId}`;
}

function schedule(cronText: string, retentionSeconds: number, full = true) {
  return {
    spec: { cronSpec: { text: cronText } },
    retentionDuration: { seconds: retentionSeconds },
    ...(full ? { fullBackupSpec: {} } : { incrementalBackupSpec: {} }),
  };
}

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
  return dbName(dbId);
}

async function expectCode(p: Promise<unknown>, code: number): Promise<void> {
  await expect(p).rejects.toMatchObject({ code });
}

describe("Spanner backup schedules", () => {
  it("creates, fetches, duplicates, validates and deletes", async () => {
    const db = await createDatabase("sched-crud");

    // Create + get round-trip.
    const [created] = await admin.createBackupSchedule({
      parent: db,
      backupScheduleId: "b-sched",
      backupSchedule: schedule("30 08 * * *", 86400),
    });
    const wantName = `${db}/backupSchedules/b-sched`;
    expect(created.name).toBe(wantName);
    expect(created.spec?.cronSpec?.text).toBe("30 08 * * *");
    expect(Number(created.retentionDuration?.seconds)).toBe(86400);
    expect(created.updateTime).toBeTruthy();
    expect(created.fullBackupSpec).toBeDefined();

    // Duplicate create → AlreadyExists.
    await expectCode(
      admin.createBackupSchedule({
        parent: db,
        backupScheduleId: "b-sched",
        backupSchedule: schedule("30 08 * * *", 86400),
      }),
      ALREADY_EXISTS,
    );

    // Fetch by name.
    const [fetched] = await admin.getBackupSchedule({ name: wantName });
    expect(fetched.name).toBe(wantName);
    expect(fetched.spec?.cronSpec?.text).toBe("30 08 * * *");

    // Missing database → NotFound.
    await expectCode(
      admin.createBackupSchedule({
        parent: dbName("sched-missing"),
        backupScheduleId: "b-sched",
        backupSchedule: schedule("30 08 * * *", 86400),
      }),
      NOT_FOUND,
    );

    // Malformed parent: bogus string and an instance path without /databases/.
    for (const parent of ["bogus", PARENT]) {
      await expectCode(
        admin.createBackupSchedule({
          parent,
          backupScheduleId: "b-sched",
          backupSchedule: schedule("30 08 * * *", 86400),
        }),
        INVALID_ARGUMENT,
      );
    }

    // Incremental spec → InvalidArgument.
    await expectCode(
      admin.createBackupSchedule({
        parent: db,
        backupScheduleId: "b-inc",
        backupSchedule: schedule("30 08 * * *", 86400, false),
      }),
      INVALID_ARGUMENT,
    );

    // Retention 5h and 400d → InvalidArgument.
    for (const seconds of [5 * 3600, 400 * 86400]) {
      await expectCode(
        admin.createBackupSchedule({
          parent: db,
          backupScheduleId: "b-ret",
          backupSchedule: schedule("30 08 * * *", seconds),
        }),
        INVALID_ARGUMENT,
      );
    }

    // List of two sorted by name, page_size 1 with next_page_token follow-up.
    const listDB = await createDatabase("sched-list");
    for (const id of ["l-b", "l-a"]) { // insert out of order
      await admin.createBackupSchedule({
        parent: listDB,
        backupScheduleId: id,
        backupSchedule: schedule("30 08 * * *", 86400),
      });
    }
    const [page1Items, , page1Raw] = await admin.listBackupSchedules(
      { parent: listDB, pageSize: 1 },
      { autoPaginate: false },
    );
    expect(page1Items).toHaveLength(1);
    expect(page1Items[0].name).toBe(`${listDB}/backupSchedules/l-a`);
    expect(page1Raw?.nextPageToken).toBeTruthy();
    const [page2Items] = await admin.listBackupSchedules(
      { parent: listDB, pageSize: 1, pageToken: page1Raw!.nextPageToken! },
      { autoPaginate: false },
    );
    expect(page2Items[0].name).toBe(`${listDB}/backupSchedules/l-b`);

    // Update retention_duration via FieldMask.
    const [updated] = await admin.updateBackupSchedule({
      backupSchedule: {
        name: wantName,
        retentionDuration: { seconds: 43200 },
      },
      updateMask: { paths: ["retention_duration"] },
    });
    expect(Number(updated.retentionDuration?.seconds)).toBe(43200);

    // Bad mask path and missing mask → InvalidArgument.
    for (const updateMask of [{ paths: ["bogus_path"] }, { paths: [] }]) {
      await expectCode(
        admin.updateBackupSchedule({
          backupSchedule: {
            name: wantName,
            retentionDuration: { seconds: 43200 },
          },
          updateMask,
        }),
        INVALID_ARGUMENT,
      );
    }

    // Delete then get → NotFound; delete again → NotFound.
    await admin.deleteBackupSchedule({ name: wantName });
    await expectCode(admin.getBackupSchedule({ name: wantName }), NOT_FOUND);
    await expectCode(admin.deleteBackupSchedule({ name: wantName }), NOT_FOUND);
  });

  it("drops the schedule along with the database", async () => {
    const db = await createDatabase("sched-drop");
    await admin.createBackupSchedule({
      parent: db,
      backupScheduleId: "b-drop",
      backupSchedule: schedule("30 08 * * *", 86400),
    });
    const wantName = `${db}/backupSchedules/b-drop`;

    await admin.dropDatabase({ database: db });
    await expectCode(admin.getBackupSchedule({ name: wantName }), NOT_FOUND);

    const db2 = await createDatabase("sched-drop");
    const [items] = await admin.listBackupSchedules(
      { parent: db2 },
      { autoPaginate: false },
    );
    expect(items).toHaveLength(0);
    await expectCode(admin.getBackupSchedule({ name: wantName }), NOT_FOUND);
  });
});
