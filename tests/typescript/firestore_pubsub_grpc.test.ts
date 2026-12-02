import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { AggregateField, FieldPath, Firestore, GrpcStatus } from "@google-cloud/firestore";
import { PubSub } from "@google-cloud/pubsub";

function host(): string {
  const h = process.env.GCP_LOCAL_HOST;
  if (!h) throw new Error("GCP_LOCAL_HOST not set");
  return h;
}

describe("firestore SDK (gRPC)", () => {
  let fs: Firestore;

  beforeAll(() => {
    process.env.FIRESTORE_EMULATOR_HOST = host();
    fs = new Firestore({ projectId: "local-project" });
  });

  afterAll(async () => {
    await fs.terminate();
  });

  it("set / get / delete document", async () => {
    const doc = fs.collection("ts-coll").doc("alice");
    await doc.set({ name: "Alice", age: 30 });
    const snap = await doc.get();
    const data = snap.data() ?? {};
    expect(data.name).toBe("Alice");
    expect(data.age).toBe(30);
    await doc.delete();
  });
});

describe("pubsub SDK (gRPC)", () => {
  let ps: PubSub;

  beforeAll(() => {
    process.env.PUBSUB_EMULATOR_HOST = host();
    process.env.PUBSUB_PROJECT_ID = "local-project";
    ps = new PubSub({ projectId: "local-project" });
  });

  afterAll(async () => {
    await ps.close();
  });

  it("publish and pull via SDK", async () => {
    const [topic] = await ps.createTopic("ts-grpc-topic");
    const [sub] = await topic.createSubscription("ts-grpc-sub");

    await topic.publishMessage({ data: Buffer.from("hello-ts-grpc") });

    const received: string[] = await new Promise((resolve) => {
      const out: string[] = [];
      const timer = setTimeout(() => {
        sub.removeAllListeners();
        resolve(out);
      }, 4000);
      sub.on("message", (m) => {
        out.push(m.data.toString());
        m.ack();
        if (out.length >= 1) {
          clearTimeout(timer);
          sub.removeAllListeners();
          resolve(out);
        }
      });
      sub.on("error", () => {
        clearTimeout(timer);
        sub.removeAllListeners();
        resolve(out);
      });
    });

    expect(received).toContain("hello-ts-grpc");
  }, 10000);
});

describe("firestore new RPCs (aggregation, collection ids, partitions, cursors)", () => {
  const cityPopulations: Array<[string, number]> = [
    ["tokyo", 100],
    ["berlin", 200],
    ["cairo", 300],
    ["sydney", 400],
    ["nairobi", 500],
  ];
  const landmarkSeeds: Array<[site: string, parent: string, lmId: string]> = [
    ["ts-site-a", "parent-1", "lm-0"],
    ["ts-site-a", "parent-1", "lm-1"],
    ["ts-site-a", "parent-1", "lm-2"],
    ["ts-site-b", "parent-2", "lm-3"],
    ["ts-site-b", "parent-2", "lm-4"],
    ["ts-site-b", "parent-2", "lm-5"],
  ];

  let fs: Firestore;

  beforeAll(async () => {
    process.env.FIRESTORE_EMULATOR_HOST = host();
    fs = new Firestore({ projectId: "local-project" });

    for (const [id, population] of cityPopulations) {
      await fs.collection("ts-cities").doc(id).set({ name: id, population });
    }
    for (const [site, parent, lmId] of landmarkSeeds) {
      await fs
        .collection(site)
        .doc(parent)
        .collection("ts-landmarks")
        .doc(lmId)
        .set({ name: lmId });
    }

    const areaRef = fs.collection("ts-areas").doc("area-1");
    await areaRef.set({ name: "area-1" });
    await areaRef.collection("ts-nested-sub").doc("sub-1").set({ name: "sub-1" });
  });

  afterAll(async () => {
    if (!fs) return;
    await Promise.allSettled([
      ...cityPopulations.map(([id]) => fs.collection("ts-cities").doc(id).delete()),
      ...landmarkSeeds.map(([site, parent, lmId]) =>
        fs.collection(site).doc(parent).collection("ts-landmarks").doc(lmId).delete()
      ),
      fs.collection("ts-areas").doc("area-1").collection("ts-nested-sub").doc("sub-1").delete(),
      fs.collection("ts-areas").doc("area-1").delete(),
    ]);
    await fs.terminate();
  });

  it("aggregates count, sum and average over the seeded cities", async () => {
    const snapshot = await fs
      .collection("ts-cities")
      .aggregate({
        countOfDocs: AggregateField.count(),
        totalPopulation: AggregateField.sum("population"),
        avgPopulation: AggregateField.average("population"),
      })
      .get();
    const data = snapshot.data();
    expect(data.countOfDocs).toBe(cityPopulations.length);
    expect(data.totalPopulation).toBe(cityPopulations.reduce((s, [, p]) => s + p, 0));
    expect(data.avgPopulation).toBeCloseTo(
      cityPopulations.reduce((s, [, p]) => s + p, 0) / cityPopulations.length
    );
  });

  it("aggregates over a filtered query", async () => {
    const snapshot = await fs
      .collection("ts-cities")
      .where("population", ">", 200)
      .aggregate({
        countOfDocs: AggregateField.count(),
        totalPopulation: AggregateField.sum("population"),
        avgPopulation: AggregateField.average("population"),
      })
      .get();
    const data = snapshot.data();
    expect(data.countOfDocs).toBe(3);
    expect(data.totalPopulation).toBe(1200);
    expect(data.avgPopulation).toBeCloseTo(400);
  });

  it("lists root and nested collection ids", async () => {
    const root = await fs.listCollections();
    const rootIds = root.map((c) => c.id);
    expect(rootIds).toContain("ts-cities");
    expect(rootIds).toContain("ts-site-a");
    expect(rootIds).toContain("ts-site-b");
    expect(rootIds).toContain("ts-areas");
    expect(rootIds).not.toContain("ts-landmarks");
    expect(rootIds).not.toContain("ts-nested-sub");

    const nested = await fs.collection("ts-areas").doc("area-1").listCollections();
    expect(nested.map((c) => c.id)).toContain("ts-nested-sub");
  });

  it("partitions a collection-group query and covers all seeded docs", async () => {
    const docsInPartitions: string[] = [];
    for await (const partition of fs.collectionGroup("ts-landmarks").getPartitions(4)) {
      const snap = await partition.toQuery().get();
      for (const doc of snap.docs) docsInPartitions.push(doc.id);
    }
    expect(docsInPartitions.length).toBeGreaterThanOrEqual(landmarkSeeds.length);
    expect(docsInPartitions.sort()).toEqual(landmarkSeeds.map(([, , id]) => id).sort());
  });

  it("reads an all-descendants collection-group query", async () => {
    const snap = await fs.collectionGroup("ts-landmarks").get();
    expect(snap.size).toBe(landmarkSeeds.length);
    expect(snap.docs.map((d) => d.id).sort()).toEqual(landmarkSeeds.map(([, , id]) => id).sort());
  });

  it("reads a startAt/endAt cursor range over the seeded cities", async () => {
    const snap = await fs
      .collection("ts-cities")
      .orderBy(FieldPath.documentId())
      .startAt("berlin")
      .endAt("sydney")
      .get();
    expect(snap.docs.map((d) => d.id)).toEqual(["berlin", "cairo", "nairobi", "sydney"]);
  });

  it("reads a startAt-only cursor range over the seeded cities", async () => {
    const snap = await fs
      .collection("ts-cities")
      .orderBy(FieldPath.documentId())
      .startAt("nairobi")
      .get();
    expect(snap.docs.map((d) => d.id)).toEqual(["nairobi", "sydney", "tokyo"]);
  });
});

describe("firestore mixed-type aggregation and clause rejection", () => {
  const seededDocs: Array<[string, number]> = [
    ["int-doc", 100],
    ["float-doc", 2.5],
  ];

  let fs: Firestore;

  beforeAll(async () => {
    process.env.FIRESTORE_EMULATOR_HOST = host();
    fs = new Firestore({ projectId: "local-project" });

    for (const [id, population] of seededDocs) {
      await fs.collection("ts-mix").doc(id).set({ population });
    }
  });

  afterAll(async () => {
    if (!fs) return;
    await Promise.allSettled(seededDocs.map(([id]) => fs.collection("ts-mix").doc(id).delete()));
    await fs.terminate();
  });

  it("sums a mixed int/double population field", async () => {
    const snapshot = await fs
      .collection("ts-mix")
      .aggregate({ total: AggregateField.sum("population") })
      .get();
    const data = snapshot.data();
    expect(data.total).toBe(102.5);
  });

  it("rejects a where clause with INVALID_ARGUMENT", async () => {
    await expect(fs.collection("ts-mix").where("population", ">", 0).get()).rejects.toMatchObject({
      code: GrpcStatus.INVALID_ARGUMENT,
    });
  });

  it("rejects a select projection with INVALID_ARGUMENT", async () => {
    await expect(fs.collection("ts-mix").select("population").get()).rejects.toMatchObject({
      code: GrpcStatus.INVALID_ARGUMENT,
    });
  });
});
