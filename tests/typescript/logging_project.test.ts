import { Logging, protos } from "@google-cloud/logging";
import type { CreateSinkRequest } from "@google-cloud/logging";
import { beforeAll, describe, expect, it } from "vitest";

const PROJECT = "local-project";

function host(): string {
  const h = process.env.GCP_LOCAL_HOST;
  if (!h) throw new Error("GCP_LOCAL_HOST not set");
  return h;
}

async function j(method: string, url: string, body?: unknown) {
  const res = await fetch(url, {
    method,
    headers: { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await res.text();
  return { status: res.status, body: text ? JSON.parse(text) : undefined };
}

function writeEntry(logId: string, text: string) {
  return j("POST", `http://${host()}/v2/entries:write`, {
    logName: `projects/${PROJECT}/logs/${logId}`,
    resource: { type: "global" },
    entries: [{ severity: "INFO", textPayload: text }],
  });
}

// The gax REST fallback throws a GoogleError. Its `message` carries the server
// error message and `httpStatusCode` carries the HTTP status. An undecodable
// body (the emulator's plain-text 404) keeps the body inside `message`.
type GcpError = Error & { code?: number; httpStatusCode?: number };

function expectGcpError(err: unknown, httpStatus: number, messagePart: string) {
  const e = err as GcpError;
  expect(e).toBeInstanceOf(Error);
  expect(e.httpStatusCode).toBe(httpStatus);
  expect(e.message).toContain(messagePart);
}

describe("logging project config (SDK)", () => {
  let logging: Logging;
  let config: NonNullable<Logging["configService"]>;
  // The metrics gapic is reachable only through the runtime v2 export.
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  let metrics: any;
  let loggingSvc: NonNullable<Logging["loggingService"]>;

  beforeAll(async () => {
    const [h, p] = host().split(":");
    const clientOptions = {
      projectId: PROJECT,
      apiEndpoint: h,
      fallback: "rest",
      apiKey: "test-api-key",
      port: Number(p),
      protocol: "http",
    } as const;
    logging = new Logging(clientOptions);
    config = logging.configService!;
    const { v2: runtimeV2 } = await import("@google-cloud/logging");
    metrics = new runtimeV2.MetricsServiceV2Client(clientOptions);
    loggingSvc = logging.loggingService!;
  });

  describe("logs", () => {
    const logId = "ts-project-log";

    it("getLogs lists a log that has entries", async () => {
      await writeEntry(logId, "before-getLogs");
      const [logs] = await logging.getLogs();
      const names = logs.map((l) => l.formattedName_ as string);
      expect(names).toContain(`projects/${PROJECT}/logs/${logId}`);
    });

    it("deleteLog removes the log and it reappears after a new entry", async () => {
      await loggingSvc.deleteLog({ logName: `projects/${PROJECT}/logs/${logId}` });
      const [logs] = await logging.getLogs();
      const names = logs.map((l) => l.formattedName_ as string);
      expect(names).not.toContain(`projects/${PROJECT}/logs/${logId}`);

      await writeEntry(logId, "after-delete");
      const [after] = await logging.getLogs();
      expect(after.map((l) => l.formattedName_ as string)).toContain(
        `projects/${PROJECT}/logs/${logId}`,
      );
    });
  });

  describe("sinks", () => {
    const name = "ts-project-sink";
    const destination = "storage.googleapis.com/ts-project-sink-bucket";

    it("create + get round-trips fields and writerIdentity", async () => {
      const sinkConfig = {
        destination,
        filter: 'severity = "ERROR"',
        description: "ts sink",
      } as CreateSinkRequest & { description?: string };
      const [sink, apiResponse] = await logging.createSink(name, sinkConfig);
      expect(apiResponse.name).toBe(name);
      expect(apiResponse.destination).toBe(destination);
      expect(apiResponse.filter).toBe('severity = "ERROR"');
      expect(apiResponse.description).toBe("ts sink");
      expect(apiResponse.writerIdentity).toBeTruthy();
      expect((apiResponse as { resourceName?: string }).resourceName).toBe(
        `projects/${PROJECT}/sinks/${name}`,
      );
      expect(apiResponse.createTime).toBeTruthy();
      expect(apiResponse.updateTime).toBeTruthy();

      const [meta] = await sink.getMetadata();
      expect(meta.name).toBe(name);
      expect(meta.destination).toBe(destination);
      expect(meta.writerIdentity).toBe(apiResponse.writerIdentity);
    });

    it("list includes the created sink", async () => {
      const [sinks] = await logging.getSinks();
      const names = sinks.map((s) => s.name);
      expect(names).toContain(name);
    });

    it("patch updates masked fields only", async () => {
      const sink = logging.sink(name);
      const [meta] = await sink.setFilter('severity = "ALERT"');
      expect(meta.filter).toBe('severity = "ALERT"');
      expect(meta.destination).toBe(destination);
      expect(meta.description).toBe("ts sink");
    });

    it("delete removes the sink and get then 404s", async () => {
      await logging.sink(name).delete();
      await expect(logging.sink(name).getMetadata()).rejects.toSatisfy((err: unknown) => {
        expectGcpError(err, 404, "not found");
        return true;
      });
    });

    it("create duplicate fails with AlreadyExists", async () => {
      await logging.createSink("ts-project-sink-dup", { destination });
      await expect(
        logging.createSink("ts-project-sink-dup", { destination }),
      ).rejects.toSatisfy((err: unknown) => {
        expectGcpError(err, 409, "already exists");
        return true;
      });
      await logging.sink("ts-project-sink-dup").delete();
    });
  });

  describe("metrics", () => {
    const name = "ts-project-metric";

    it("create + get round-trips fields", async () => {
      const [metric] = await metrics.createLogMetric({
        parent: `projects/${PROJECT}`,
        metric: { name, filter: "severity>=ERROR", description: "ts metric" },
      });
      expect(metric.name).toBe(name);
      expect(metric.filter).toBe("severity>=ERROR");
      expect(metric.description).toBe("ts metric");
      expect(metric.resourceName).toBe(`projects/${PROJECT}/metrics/${name}`);
      expect(metric.createTime).toBeTruthy();
      expect(metric.updateTime).toBeTruthy();

      const [got] = await metrics.getLogMetric({
        metricName: `projects/${PROJECT}/metrics/${name}`,
      });
      expect(got.name).toBe(name);
      expect(got.filter).toBe("severity>=ERROR");
    });

    it("list includes the created metric", async () => {
      const [res] = await metrics.listLogMetrics({ parent: `projects/${PROJECT}` });
      expect((res.metrics || []).map((m: { name?: string }) => m.name)).toContain(name);
    });

    it("update changes the filter", async () => {
      const [metric] = await metrics.updateLogMetric({
        metricName: `projects/${PROJECT}/metrics/${name}`,
        metric: { name, filter: "severity>=CRITICAL" },
      });
      expect(metric.filter).toBe("severity>=CRITICAL");
      expect(metric.name).toBe(name);
    });

    it("delete removes the metric and get then 404s", async () => {
      await metrics.deleteLogMetric({ metricName: `projects/${PROJECT}/metrics/${name}` });
      await expect(
        metrics.getLogMetric({ metricName: `projects/${PROJECT}/metrics/${name}` }),
      ).rejects.toSatisfy((err: unknown) => {
        expectGcpError(err, 404, "not found");
        return true;
      });
    });

    it("create duplicate fails with AlreadyExists", async () => {
      const dup = "ts-project-metric-dup";
      await metrics.createLogMetric({
        parent: `projects/${PROJECT}`,
        metric: { name: dup, filter: "severity>=ERROR" },
      });
      await expect(
        metrics.createLogMetric({
          parent: `projects/${PROJECT}`,
          metric: { name: dup, filter: "severity>=ERROR" },
        }),
      ).rejects.toSatisfy((err: unknown) => {
        expectGcpError(err, 409, "already exists");
        return true;
      });
      await metrics.deleteLogMetric({ metricName: `projects/${PROJECT}/metrics/${dup}` });
    });
  });

  describe("exclusions", () => {
    const name = "ts-project-exclusion";

    it("create + get round-trips fields", async () => {
      const [exclusion, apiResponse] = await config.createExclusion({
        parent: `projects/${PROJECT}`,
        exclusion: { name, filter: "severity=DEBUG", description: "ts exclusion" },
      });
      expect(apiResponse.name).toBe(name);
      expect(apiResponse.filter).toBe("severity=DEBUG");
      expect(apiResponse.description).toBe("ts exclusion");
      expect(apiResponse.createTime).toBeTruthy();
      expect(apiResponse.updateTime).toBeTruthy();

      const [got] = await config.getExclusion({
        name: `projects/${PROJECT}/exclusions/${name}`,
      });
      expect(got.name).toBe(name);
      expect(got.filter).toBe("severity=DEBUG");
    });

    it("list includes the created exclusion", async () => {
      const [exclusions] = await config.listExclusions({
        parent: `projects/${PROJECT}`,
      });
      expect((exclusions || []).map((e: { name?: string }) => e.name)).toContain(name);
    });

    it("patch updates the filter via updateMask", async () => {
      const [updated] = await config.updateExclusion({
        name: `projects/${PROJECT}/exclusions/${name}`,
        exclusion: { filter: "severity=INFO" },
        updateMask: { paths: ["filter"] },
      });
      expect(updated.filter).toBe("severity=INFO");
      expect(updated.description).toBe("ts exclusion");
    });

    it("delete removes the exclusion and get then 404s", async () => {
      await config.deleteExclusion({
        name: `projects/${PROJECT}/exclusions/${name}`,
      });
      await expect(
        config.getExclusion({ name: `projects/${PROJECT}/exclusions/${name}` }),
      ).rejects.toSatisfy((err: unknown) => {
        expectGcpError(err, 404, "not found");
        return true;
      });
    });

    it("create duplicate fails with AlreadyExists", async () => {
      await config.createExclusion({
        parent: `projects/${PROJECT}`,
        exclusion: { name: "ts-project-exclusion-dup", filter: "severity=DEBUG" },
      });
      await expect(
        config.createExclusion({
          parent: `projects/${PROJECT}`,
          exclusion: { name: "ts-project-exclusion-dup", filter: "severity=DEBUG" },
        }),
      ).rejects.toSatisfy((err: unknown) => {
        expectGcpError(err, 409, "already exists");
        return true;
      });
      await config.deleteExclusion({
        name: `projects/${PROJECT}/exclusions/ts-project-exclusion-dup`,
      });
    });
  });
});
