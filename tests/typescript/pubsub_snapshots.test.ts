import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { PubSub, Snapshot, Subscription, Topic } from "@google-cloud/pubsub";

function host(): string {
  const h = process.env.GCP_LOCAL_HOST;
  if (!h) throw new Error("GCP_LOCAL_HOST not set");
  return h;
}

const PROJECT = "local-project";

describe("pubsub SDK snapshots, lists and seek (gRPC)", () => {
  let ps: PubSub;

  beforeAll(() => {
    process.env.PUBSUB_EMULATOR_HOST = host();
    process.env.PUBSUB_PROJECT_ID = PROJECT;
    ps = new PubSub({ projectId: PROJECT });
  });

  afterAll(async () => {
    await ps.close();
  });

  async function pullData(
    sub: Subscription,
    max = 10,
  ): Promise<{ data: string[]; ackIds: string[] }> {
    const received: { data: string; ackId: string }[] = await new Promise(
      (resolve, reject) => {
        const out: { data: string; ackId: string }[] = [];
        const timer = setTimeout(() => {
          sub.removeAllListeners();
          sub.close().catch(() => {});
          resolve(out);
        }, 4000);
        sub.on("message", (m) => {
          out.push({ data: m.data.toString(), ackId: m.ackId });
          m.ack();
          if (out.length >= max) {
            clearTimeout(timer);
            sub.removeAllListeners();
            sub.close().catch(() => {});
            resolve(out);
          }
        });
        sub.on("error", (e) => {
          clearTimeout(timer);
          sub.removeAllListeners();
          sub.close().catch(() => {});
          reject(e);
        });
        sub.open();
      },
    );
    return {
      data: received.map((m) => m.data),
      ackIds: received.map((m) => m.ackId),
    };
  }

  it("getTopics returns full topics and labels round-trip", async () => {
    const [topic] = await ps.createTopic("snap-t1");
    expect(topic).toBeInstanceOf(Topic);

    await topic.setMetadata({ labels: { env: "dev" } });
    const [meta] = await topic.getMetadata();
    expect(meta.labels).toEqual({ env: "dev" });

    const [topics] = await ps.getTopics();
    const names = topics.map((t) => t.name);
    expect(names).toContain(`projects/${PROJECT}/topics/snap-t1`);
    const ours = topics.find((t) => t.name === `projects/${PROJECT}/topics/snap-t1`);
    expect(ours).toBeDefined();
    expect(ours!.metadata?.labels).toEqual({ env: "dev" });
  });

  it("getSubscriptions returns full subscriptions", async () => {
    const [topic] = await ps.topic("snap-t1").get();
    const [sub] = await ps.createSubscription(topic, "snap-s1", {
      ackDeadlineSeconds: 30,
      labels: { team: "qa" },
    });
    expect(sub).toBeInstanceOf(Subscription);

    const [subs] = await ps.getSubscriptions();
    const ours = subs.find((s) => s.name === `projects/${PROJECT}/subscriptions/snap-s1`);
    expect(ours).toBeDefined();
    const [meta] = await ours!.getMetadata();
    expect(meta.topic).toBe(`projects/${PROJECT}/topics/snap-t1`);
    expect(meta.ackDeadlineSeconds).toBe(30);
    expect(meta.labels).toEqual({ team: "qa" });
  });

  it("createSnapshot, list, duplicate name and delete", async () => {
    const [topic] = await ps.topic("snap-t1").get();
    const [sub] = await ps.topic("snap-t1").get().then(() => [
      ps.subscription("snap-s1"),
    ]);
    await sub.get();

    const [snap] = await sub.createSnapshot("snap-a");
    expect(snap).toBeInstanceOf(Snapshot);
    expect(snap.name).toBe(`projects/${PROJECT}/snapshots/snap-a`);
    expect(snap.metadata?.topic).toBe(`projects/${PROJECT}/topics/snap-t1`);

    // Duplicate name is rejected.
    await expect(sub.createSnapshot("snap-a")).rejects.toMatchObject({
      code: 6,
    });

    const [snaps] = await ps.getSnapshots();
    const names = snaps.map((s) => s.name);
    expect(names).toContain(`projects/${PROJECT}/snapshots/snap-a`);

    await snap.delete();
    const [after] = await ps.getSnapshots();
    expect(after.map((s) => s.name)).not.toContain(
      `projects/${PROJECT}/snapshots/snap-a`,
    );
  });

  it("snapshot labels update via v1 SubscriberClient", async () => {
    const topic = ps.topic("snap-t1");
    await topic.get();
    const sub = ps.subscription("snap-s1");
    await sub.get();

    await sub.createSnapshot("snap-labels");
    const updated = await new Promise((resolve, reject) => {
      ps.request(
        {
          client: "SubscriberClient",
          method: "updateSnapshot",
          reqOpts: {
            snapshot: {
              name: `projects/${PROJECT}/snapshots/snap-labels`,
              labels: { stage: "two" },
            },
            updateMask: { paths: ["labels"] },
          },
        },
        (err: Error | null, resp: { labels?: Record<string, string> } | undefined) => {
          if (err) {
            reject(err);
            return;
          }
          resolve(resp);
        },
      );
    });
    expect(updated.labels).toEqual({ stage: "two" });

    const [snaps] = await ps.getSnapshots();
    const ours = snaps.find(
      (s) => s.name === `projects/${PROJECT}/snapshots/snap-labels`,
    );
    expect(ours?.metadata?.labels).toEqual({ stage: "two" });

    await ps.snapshot("snap-labels").delete();
  });

  it("seek(time) drops messages at or before the cutoff", async () => {
    const [topic] = await ps.createTopic("snap-seek-t");
    const [sub] = await ps.createSubscription(topic, "snap-seek-ts", {
      ackDeadlineSeconds: 30,
    });

    await topic.publishMessage({ data: Buffer.from("early-1") });
    await topic.publishMessage({ data: Buffer.from("early-2") });
    // The SDK converts the Date to a Timestamp with millisecond precision, so the
    // cutoff must land in a wall-clock second after the early batch. Sleep to the
    // next second boundary.
    await new Promise((r) => setTimeout(r, 1050 - (Date.now() % 1000)));
    const cutoff = new Date();
    await topic.publishMessage({ data: Buffer.from("late-1") });
    await topic.publishMessage({ data: Buffer.from("late-2") });

    // Keep the backlog unacked: seek only rewinds what is still queued.
    await sub.seek(cutoff);

    const after = await pullData(sub, 10);
    expect(after.data.sort()).toEqual(["late-1", "late-2"]);
  });

  it("seek(snapshot) replays messages published after the snapshot", async () => {
    const [topic] = await ps.createTopic("snap-replay-t");
    const [sub] = await ps.createSubscription(topic, "snap-replay-s", {
      ackDeadlineSeconds: 30,
    });

    await topic.publishMessage({ data: Buffer.from("pre-1") });
    const [snap] = await sub.createSnapshot("snap-rewind");
    await topic.publishMessage({ data: Buffer.from("post-1") });
    await topic.publishMessage({ data: Buffer.from("post-2") });

    // Keep the backlog unacked: seek drops entries up to the snapshot offset.
    await sub.seek("snap-rewind");
    const replay = await pullData(sub, 10);
    expect(replay.data.sort()).toEqual(["post-1", "post-2"]);
    void snap;
  });

  it("seek does not resurface acked messages", async () => {
    const [topic] = await ps.createTopic("snap-acked-t");
    const [sub] = await ps.createSubscription(topic, "snap-acked-s", {
      ackDeadlineSeconds: 30,
    });

    await topic.publishMessage({ data: Buffer.from("kept-1") });
    await sub.createSnapshot("snap-acked");
    await topic.publishMessage({ data: Buffer.from("post-1") });

    const first = await pullData(sub, 10);
    expect(first.data.sort()).toEqual(["kept-1", "post-1"]);

    // Acked backlog is expunged; seek must not bring it back.
    await sub.seek("snap-acked");
    const after = await pullData(sub, 10);
    expect(after.data).toEqual([]);
  });

  it("modifyPushConfig sets and clears the push endpoint", async () => {
    const [topic] = await ps.createTopic("snap-push-t");
    const [sub] = await ps.createSubscription(topic, "snap-push-s");

    await sub.modifyPushConfig({
      pushEndpoint: "https://example.com/hook",
    });
    const [withPush] = await sub.getMetadata();
    expect(withPush.pushConfig?.pushEndpoint).toBe("https://example.com/hook");

    // An empty config clears pushing.
    await sub.modifyPushConfig({});
    const [cleared] = await sub.getMetadata();
    const pc = cleared.pushConfig;
    const hasEndpoint = pc && pc.pushEndpoint && pc.pushEndpoint !== "";
    expect(hasEndpoint).toBeFalsy();
  });
});
