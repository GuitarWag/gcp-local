import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { PubSub, SchemaTypes, SchemaViews, Encodings } from "@google-cloud/pubsub";

const PROJECT_ID = "local-project";
const PROJECT_PATH = `projects/${PROJECT_ID}`;
const AVRO_DEFINITION =
  '{"type":"record","name":"GeoPoint","fields":[{"name":"latitude","type":"double"}]}';

function host(): string {
  const h = process.env.GCP_LOCAL_HOST;
  if (!h) throw new Error("GCP_LOCAL_HOST not set");
  return h;
}

describe("pubsub schemas (high-level)", () => {
  let ps: PubSub;

  beforeAll(() => {
    process.env.PUBSUB_EMULATOR_HOST = host();
    process.env.PUBSUB_PROJECT_ID = PROJECT_ID;
    ps = new PubSub({ projectId: PROJECT_ID });
  });

  afterAll(async () => {
    await ps.close();
  });

  it("get / list / validateMessage / delete via high-level API", async () => {
    const client = await ps.getSchemaClient();
    // The high-level `schema.create()` passes the full name as schemaId,
    // which the emulator does not tolerate, so create via the low-level client.
    const [created] = await client.createSchema({
      parent: PROJECT_PATH,
      schemaId: "ts-lifecycle",
      schema: { type: SchemaTypes.Avro, definition: AVRO_DEFINITION },
    });
    expect(created.name).toBe(`${PROJECT_PATH}/schemas/ts-lifecycle`);
    expect(created.definition).toBe(AVRO_DEFINITION);
    const originalRevision = created.revisionId!;
    expect(originalRevision).toBeTruthy();

    const schema = ps.schema("ts-lifecycle");
    const full = await schema.get();
    expect(full.name).toBe(`${PROJECT_PATH}/schemas/ts-lifecycle`);
    expect(String(full.type)).toMatch(/AVRO/i);
    expect(full.definition).toBe(AVRO_DEFINITION);
    expect(full.revisionId).toBe(originalRevision);

    const basic = await schema.get(SchemaViews.Basic);
    expect(basic.name).toBe(`${PROJECT_PATH}/schemas/ts-lifecycle`);
    expect(basic.definition ?? "").toBe("");

    const listed: Array<{ name?: string; definition?: string; revisionId?: string }> = [];
    for await (const s of ps.listSchemas()) {
      listed.push(s);
    }
    const entry = listed.find((s) => s.name === `${PROJECT_PATH}/schemas/ts-lifecycle`);
    expect(entry).toBeTruthy();
    expect(entry?.definition ?? "").toBe("");

    await schema.validateMessage(Buffer.from("hello"), Encodings.Json);

    await schema.delete();
    await expect(ps.schema("ts-lifecycle").get()).rejects.toThrow();
  });
});

describe("pubsub schemas (SchemaServiceClient)", () => {
  let ps: PubSub;
  let client: Awaited<ReturnType<PubSub["getSchemaClient"]>>;

  beforeAll(async () => {
    process.env.PUBSUB_EMULATOR_HOST = host();
    process.env.PUBSUB_PROJECT_ID = PROJECT_ID;
    ps = new PubSub({ projectId: PROJECT_ID });
    client = await ps.getSchemaClient();
  });

  afterAll(async () => {
    await ps.close();
  });

  it("create / get / commit / rollback / listRevisions / deleteRevision / delete", async () => {
    const [created] = await client.createSchema({
      parent: PROJECT_PATH,
      schemaId: "ts-client",
      schema: { type: SchemaTypes.Avro, definition: AVRO_DEFINITION },
    });
    expect(created.name).toBe(`${PROJECT_PATH}/schemas/ts-client`);
    expect(created.definition).toBe(AVRO_DEFINITION);
    const originalRevision = created.revisionId!;
    expect(originalRevision).toBeTruthy();

    // Duplicate create fails ALREADY_EXISTS
    await expect(
      client.createSchema({
        parent: PROJECT_PATH,
        schemaId: "ts-client",
        schema: { type: SchemaTypes.Avro, definition: AVRO_DEFINITION },
      }),
    ).rejects.toThrow();

    // Get: unset view returns FULL
    const [full] = await client.getSchema({
      name: `${PROJECT_PATH}/schemas/ts-client`,
    });
    expect(full.definition).toBe(AVRO_DEFINITION);

    // Get BASIC: definition omitted
    const [basic] = await client.getSchema({
      name: `${PROJECT_PATH}/schemas/ts-client`,
      view: SchemaViews.Basic,
    });
    expect(basic.definition ?? "").toBe("");

    // Commit a new revision; it becomes head
    const [committed] = await client.commitSchema({
      name: `${PROJECT_PATH}/schemas/ts-client`,
      schema: {
        type: SchemaTypes.ProtocolBuffer,
        definition: 'syntax = "proto3"; message Point { double lat = 1; }',
      },
    });
    expect(committed.revisionId).toBeTruthy();
    expect(committed.revisionId).not.toBe(originalRevision);
    expect(String(committed.type)).toMatch(/PROTOCOL_BUFFER/i);
    expect(committed.definition).toBeTruthy();

    // ListRevisions: newest first, head is the committed revision
    const [revisions] = await client.listSchemaRevisions({
      name: `${PROJECT_PATH}/schemas/ts-client`,
      view: SchemaViews.Full,
    });
    expect(revisions.length).toBe(2);
    expect(revisions[0].revisionId).toBe(committed.revisionId);
    expect(revisions[1].revisionId).toBe(originalRevision);

    // Rollback to the original revision; a fresh revision is created and becomes head
    const [rolledBack] = await client.rollbackSchema({
      name: `${PROJECT_PATH}/schemas/ts-client`,
      revisionId: originalRevision,
    });
    expect(rolledBack.revisionId).toBeTruthy();
    expect(rolledBack.revisionId).not.toBe(originalRevision);
    expect(rolledBack.revisionId).not.toBe(committed.revisionId);
    expect(rolledBack.definition).toBe(AVRO_DEFINITION);

    const [afterRollback] = await client.listSchemaRevisions({
      name: `${PROJECT_PATH}/schemas/ts-client`,
      view: SchemaViews.Full,
    });
    expect(afterRollback.length).toBe(3);
    expect(afterRollback[0].revisionId).toBe(rolledBack.revisionId);

    // Get a specific revision by @revisionId
    const [specific] = await client.getSchema({
      name: `${PROJECT_PATH}/schemas/ts-client@${originalRevision}`,
      view: SchemaViews.Full,
    });
    expect(specific.revisionId).toBe(originalRevision);
    expect(specific.definition).toBe(AVRO_DEFINITION);

    // Delete the head revision; the committed revision becomes head
    const [remaining] = await client.deleteSchemaRevision({
      name: `${PROJECT_PATH}/schemas/ts-client`,
      revisionId: rolledBack.revisionId!,
    });
    expect(remaining.revisionId).toBe(committed.revisionId);

    const [afterDelete] = await client.listSchemaRevisions({
      name: `${PROJECT_PATH}/schemas/ts-client`,
      view: SchemaViews.Full,
    });
    expect(afterDelete.length).toBe(2);
    expect(afterDelete.map((r) => r.revisionId)).not.toContain(rolledBack.revisionId);

    // Delete the schema; later get fails NOT_FOUND
    await client.deleteSchema({ name: `${PROJECT_PATH}/schemas/ts-client` });
    await expect(
      client.getSchema({ name: `${PROJECT_PATH}/schemas/ts-client` }),
    ).rejects.toThrow();
  });

  it("validation errors", async () => {
    // Get of a missing schema fails NOT_FOUND
    await expect(client.getSchema({ name: `${PROJECT_PATH}/schemas/ts-missing` })).rejects.toThrow();

    // ValidateSchema with an empty definition fails INVALID_ARGUMENT
    await expect(
      client.validateSchema({
        parent: PROJECT_PATH,
        schema: { type: SchemaTypes.Avro, definition: "" },
      }),
    ).rejects.toThrow();

    // ValidateSchema with an unspecified type fails INVALID_ARGUMENT
    await expect(
      client.validateSchema({
        parent: PROJECT_PATH,
        schema: { type: "TYPE_UNSPECIFIED" as never, definition: AVRO_DEFINITION },
      }),
    ).rejects.toThrow();

    // ValidateMessage ad-hoc with an empty definition fails INVALID_ARGUMENT
    await expect(
      client.validateMessage({
        parent: PROJECT_PATH,
        schema: { type: SchemaTypes.Avro, definition: "" },
        message: Buffer.from("hello"),
        encoding: Encodings.Json,
      }),
    ).rejects.toThrow();

    // ValidateMessage by ID with a missing schema fails NOT_FOUND
    await expect(
      client.validateMessage({
        parent: PROJECT_PATH,
        name: `${PROJECT_PATH}/schemas/ts-missing`,
        message: Buffer.from("hello"),
        encoding: Encodings.Json,
      }),
    ).rejects.toThrow();

    // ValidateMessage ad-hoc with a valid definition succeeds
    await client.validateMessage({
      parent: PROJECT_PATH,
      schema: { type: SchemaTypes.Avro, definition: AVRO_DEFINITION },
      message: Buffer.from("hello"),
      encoding: Encodings.Json,
    });

    // ValidateSchema on a valid config succeeds
    await client.validateSchema({
      parent: PROJECT_PATH,
      schema: { type: SchemaTypes.Avro, definition: AVRO_DEFINITION },
    });

    // ValidateMessage against an existing schema succeeds
    await client.createSchema({
      parent: PROJECT_PATH,
      schemaId: "ts-validate",
      schema: { type: SchemaTypes.Avro, definition: AVRO_DEFINITION },
    });
    await client.validateMessage({
      parent: PROJECT_PATH,
      name: `${PROJECT_PATH}/schemas/ts-validate`,
      message: Buffer.from("hello"),
      encoding: Encodings.Json,
    });

    // Delete the only revision of the schema; fails INVALID_ARGUMENT
    const [stored] = await client.getSchema({
      name: `${PROJECT_PATH}/schemas/ts-validate`,
      view: SchemaViews.Full,
    });
    await expect(
      client.deleteSchemaRevision({
        name: `${PROJECT_PATH}/schemas/ts-validate`,
        revisionId: stored.revisionId!,
      }),
    ).rejects.toThrow();

    await client.deleteSchema({ name: `${PROJECT_PATH}/schemas/ts-validate` });
  });
});
