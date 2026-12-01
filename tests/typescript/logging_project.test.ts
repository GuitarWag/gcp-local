import { describe, expect, it } from "vitest";
import { Logging } from "@google-cloud/logging";

const PROJECT = "local-project";
const LOG_NAME = `ts-log-${Math.random().toString(36).slice(2, 10)}`;
const SINK_NAME = `ts-sink-${Math.random().toString(36).slice(2, 10)}`;
const DUP_SINK_NAME = `ts-sink-dup-${Math.random().toString(36).slice(2, 10)}`;

process.env.GOOGLE_CLOUD_PROJECT = PROJECT;

function hostSplit(): { host: string; port: number } {
  const h = process.env.GCP_LOCAL_HOST;
  if (!h) throw new Error("GCP_LOCAL_HOST not set");
  const i = h.lastIndexOf(":");
  if (i < 0) throw new Error(`bad GCP_LOCAL_HOST: ${h}`);
  return { host: h.slice(0, i), port: Number(h.slice(i + 1)) };
}

// Anonymous auth. The REST fallback stub calls auth.fetch(url, init) and needs
// getRequestHeaders so it never enters the credential path; the emulator needs
// no credentials.
function anonymousAuth(): any {
  return {
    getRequestHeaders: async () => ({}),
    fetch: async (url: string, init: any) => await fetch(url, init),
  };
}

function newLogging(): Logging {
  const { host, port } = hostSplit();
  return new Logging({
    fallback: true,
    protocol: "http",
    apiEndpoint: host,
    port,
    auth: anonymousAuth(),
  } as any);
}

async function seedLog(logName: string): Promise<void> {
  const { host, port } = hostSplit();
  const res = await fetch(`http://${host}:${port}/v2/entries:write`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      logName: `projects/${PROJECT}/logs/${logName}`,
      resource: { type: "global" },
      entries: [{ severity: "INFO", textPayload: "ts-seeded" }],
    }),
  });
  const text = await res.text();
  if (res.status !== 200) {
    throw new Error(`entries:write failed: ${res.status} ${text}`);
  }
}

describe("logging: logs and sinks over REST fallback", () => {
  it("logs: seed, list, delete, 404 on missing delete", async () => {
    const logging = newLogging();
    await seedLog(LOG_NAME);

    const [logs] = await logging.getLogs();
    expect(logs.some((l) => l.name === LOG_NAME)).toBe(true);

    const log = logs.find((l) => l.name === LOG_NAME)!;
    await log.delete();

    const [afterDelete] = await logging.getLogs();
    expect(afterDelete.some((l) => l.name === LOG_NAME)).toBe(false);

    const err = await logging
      .log("ts-log-missing")
      .delete()
      .catch((e: any) => e);
    expect(err).toBeInstanceOf(Error);
    expect(err.message).toContain("log not found");
    expect(err.code).toBe(5);
    expect(err.httpStatusCode).toBe(404);
  });

  it("sinks: create, list, metadata round-trip, delete, 404 after delete, 409 on duplicate", async () => {
    const logging = newLogging();

    const [sink, resp] = await logging.createSink(SINK_NAME, {
      destination: "storage.googleapis.com/ts-bucket",
      filter: "severity>=ERROR",
      description: "ts sink",
      includeChildren: true,
    } as any);
    expect(resp.name).toBe(SINK_NAME);
    expect(resp.destination).toBe("storage.googleapis.com/ts-bucket");

    const [sinks] = await logging.getSinks();
    expect(sinks.some((s) => s.name === SINK_NAME)).toBe(true);

    const [metadata] = await sink.getMetadata();
    expect(metadata.name).toBe(SINK_NAME);
    expect(metadata.destination).toBe("storage.googleapis.com/ts-bucket");
    expect(metadata.filter).toBe("severity>=ERROR");

    const [updated] = await sink.setMetadata({
      destination: "pubsub.googleapis.com/topics/ts-topic",
      filter: "severity>=CRITICAL",
    } as any);
    expect(updated.name).toBe(SINK_NAME);
    expect(updated.destination).toBe("pubsub.googleapis.com/topics/ts-topic");
    expect(updated.filter).toBe("severity>=CRITICAL");

    const dupErr = await logging
      .createSink(DUP_SINK_NAME, { destination: "storage.googleapis.com/ts-dup-bucket" } as any)
      .then(() => {
        return logging.createSink(DUP_SINK_NAME, { destination: "storage.googleapis.com/ts-dup-bucket" } as any);
      })
      .catch((e: any) => e);
    expect(dupErr).toBeInstanceOf(Error);
    expect(dupErr.message).toContain("already exists");
    expect(dupErr.code).toBe(10);
    expect(dupErr.httpStatusCode).toBe(409);

    await sink.delete();

    const err = await sink.getMetadata().catch((e: any) => e);
    expect(err).toBeInstanceOf(Error);
    expect(err.message).toContain("not found");
    expect(err.code).toBe(5);
    expect(err.httpStatusCode).toBe(404);
  });
});
