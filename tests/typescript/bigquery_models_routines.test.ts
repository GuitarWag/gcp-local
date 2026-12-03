import { BigQuery } from "@google-cloud/bigquery";
import { beforeAll, describe, expect, it } from "vitest";

const PROJECT = "local-project";
const DATASET = "ts-models-routines";
const MODEL_ID = "ts-seeded-model";
const ROUTINE_ID = "ts-seeded-routine";

function host(): string {
  const h = process.env.GCP_LOCAL_HOST;
  if (!h) throw new Error("GCP_LOCAL_HOST not set");
  return h;
}

function base(): string {
  return `http://${host()}/bigquery/v2/projects/${PROJECT}/datasets/${DATASET}`;
}

function newClient(): BigQuery {
  const h = process.env.GCP_LOCAL_HOST;
  if (!h) throw new Error("GCP_LOCAL_HOST not set");
  return new BigQuery({ projectId: PROJECT, apiEndpoint: `http://${h}` });
}

async function seedModel(body: Record<string, unknown>) {
  const res = await fetch(`http://${host()}/admin/bigquery/models`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  const text = await res.text();
  return { status: res.status, body: text ? JSON.parse(text) : undefined };
}

async function rawGet(url: string) {
  const res = await fetch(url);
  const text = await res.text();
  return { status: res.status, body: text ? JSON.parse(text) : undefined };
}

describe("bigquery models and routines", () => {
  beforeAll(async () => {
    const dataset = newClient().dataset(DATASET);
    await dataset.create();
  });

  it("seeds a model via raw admin route, lists and gets it via the SDK", async () => {
    const bigquery = newClient();
    const dataset = bigquery.dataset(DATASET);

    const seed = await seedModel({
      datasetId: DATASET,
      modelId: MODEL_ID,
      friendlyName: "ts model",
      description: "seeded by ts",
      labels: { team: "ts" },
    });
    expect(seed.status).toBe(200);
    expect(seed.body.modelReference).toEqual({
      projectId: PROJECT,
      datasetId: DATASET,
      modelId: MODEL_ID,
    });

    const [models] = await dataset.getModels();
    expect(models.map((m) => m.id)).toContain(MODEL_ID);

    const [model, metadata] = await dataset.model(MODEL_ID).get();
    expect(model.metadata.modelReference.modelId).toBe(MODEL_ID);
    expect(metadata.friendlyName).toBe("ts model");
    expect(metadata.description).toBe("seeded by ts");
    expect(metadata.labels).toEqual({ team: "ts" });
  });

  it("deletes the model via the SDK and 404s on raw get and patch", async () => {
    const bigquery = newClient();
    const dataset = bigquery.dataset(DATASET);

    const model = dataset.model(MODEL_ID);
    await model.delete();

    const get = await rawGet(`${base()}/models/${MODEL_ID}`);
    expect(get.status).toBe(404);

    const patch = await fetch(`${base()}/models/${MODEL_ID}`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ friendlyName: "nope" }),
    });
    expect(patch.status).toBe(404);
  });

  it("creates, reads, updates and deletes a routine via the SDK", async () => {
    const bigquery = newClient();
    const dataset = bigquery.dataset(DATASET);

    const [before] = await dataset.getRoutines();
    expect(before.map((r) => r.id)).not.toContain(ROUTINE_ID);

    const [routine, created] = await dataset.createRoutine(ROUTINE_ID, {
      routineType: "SCALAR_FUNCTION",
      language: "SQL",
      definitionBody: 'CONCAT("ts", x)',
      description: "created by ts",
      arguments: [
        {
          name: "x",
          dataType: { typeKind: "STRING" },
        },
      ],
    });
    expect(created.routineReference).toEqual({
      projectId: PROJECT,
      datasetId: DATASET,
      routineId: ROUTINE_ID,
    });

    const [listed] = await dataset.getRoutines();
    expect(listed.map((r) => r.id)).toContain(ROUTINE_ID);

    const [, fetched] = await dataset.routine(ROUTINE_ID).get();
    expect(fetched.routineReference.routineId).toBe(ROUTINE_ID);
    expect(fetched.description).toBe("created by ts");

    const updates = {
      description: "updated by ts",
      definitionBody: 'CONCAT("ts-2", x)',
    };
    const [updated] = await dataset
      .routine(ROUTINE_ID)
      .setMetadata({ ...fetched, ...updates });
    expect(updated.description).toBe("updated by ts");
    expect(updated.definitionBody).toBe('CONCAT("ts-2", x)');
    expect(updated.routineReference.routineId).toBe(ROUTINE_ID);
    expect(updated.arguments).toEqual(created.arguments);

    // The emulator 404s on routine get after delete.
    await dataset.routine(ROUTINE_ID).delete();
    const after = await rawGet(`${base()}/routines/${ROUTINE_ID}`);
    expect(after.status).toBe(404);
  });
});
