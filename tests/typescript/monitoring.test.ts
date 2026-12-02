import { google } from "googleapis";
import type { monitoring_v3 } from "googleapis";
import { afterAll, beforeAll, describe, expect, it } from "vitest";

const PROJECT = "local-project";

function host(): string {
  const h = process.env.GCP_LOCAL_HOST;
  if (!h) throw new Error("GCP_LOCAL_HOST not set");
  return h;
}

type Monitoring = monitoring_v3.Monitoring;

let mon: Monitoring;

beforeAll(() => {
  // googleapis builds every request URL from the version-level rootUrl
  // (default https://monitoring.googleapis.com/). Setting it on the shared
  // context redirects every method to the emulator, which serves the same
  // /v3/ prefix.
  mon = google.monitoring("v3") as Monitoring;
  mon.context._options.rootUrl = `http://${host()}/`;
});

afterAll(() => {
  delete mon.context._options.rootUrl;
});

describe("monitoring metricDescriptors", () => {
  it("create returns a name with the metric type, list contains the descriptor", async () => {
    const created = await mon.projects.metricDescriptors.create({
      name: `projects/${PROJECT}`,
      requestBody: {
        type: "custom.googleapis.com/ts/test",
        metricKind: "GAUGE",
        valueType: "DOUBLE",
        displayName: "ts smoke",
      },
    });
    expect(created.data.name).toBe(
      `projects/${PROJECT}/metricDescriptors/custom.googleapis.com/ts/test`,
    );

    const list = await mon.projects.metricDescriptors.list({
      name: `projects/${PROJECT}`,
    });
    const names = (list.data.metricDescriptors ?? []).map((d) => d.name);
    expect(names).toContain(created.data.name);
  });
});

describe("monitoring alertPolicies", () => {
  it("create, patch and delete a policy", async () => {
    const created = await mon.projects.alertPolicies.create({
      name: `projects/${PROJECT}`,
      requestBody: {
        displayName: "ts smoke policy",
        combiner: "OR",
        conditions: [{ displayName: "ts condition" }],
      },
    });
    const policy = created.data;
    expect(policy.name).toMatch(
      new RegExp(`^projects/${PROJECT}/alertPolicies/\\d+$`),
    );
    expect(policy.creationRecord).toBeTruthy();

    const list = await mon.projects.alertPolicies.list({
      name: `projects/${PROJECT}`,
    });
    const names = (list.data.alertPolicies ?? []).map((p) => p.name);
    expect(names).toContain(policy.name);

    const patched = await mon.projects.alertPolicies.patch({
      name: policy.name as string,
      updateMask: "displayName",
      requestBody: { displayName: "renamed" },
    });
    expect(patched.data.displayName).toBe("renamed");
    expect(patched.data.combiner).toBe("OR");

    await mon.projects.alertPolicies.delete({ name: policy.name as string });
    await expect(
      mon.projects.alertPolicies.get({ name: policy.name as string }),
    ).rejects.toMatchObject({ code: 404 });
  });
});

describe("monitoring alerts", () => {
  it("list on an empty project returns an empty alerts array with totalSize 0", async () => {
    // googleapis 144's monitoring v3 client does not expose a projects.alerts
    // resource at all (verified against the installed package), so this
    // request goes out as raw HTTP. The emulator serves it at the same
    // /v3/projects/{p}/alerts route the SDK would have used.
    const res = await fetch(`http://${host()}/v3/projects/${PROJECT}/alerts`);
    expect(res.status).toBe(200);
    const body = (await res.json()) as { alerts?: unknown[]; totalSize?: number };
    expect(Array.isArray(body.alerts)).toBe(true);
    expect(body.alerts).toEqual([]);
    expect(body.totalSize).toBe(0);
  });
});

describe("monitoring notificationChannels", () => {
  it("create returns a name with a numeric id and list contains the channel", async () => {
    const created = await mon.projects.notificationChannels.create({
      name: `projects/${PROJECT}`,
      requestBody: {
        type: "email",
        labels: { email_address: "ts@example.com" },
      },
    });
    const channel = created.data;
    expect(channel.name).toMatch(
      new RegExp(`^projects/${PROJECT}/notificationChannels/\\d+$`),
    );
    expect(channel.creationRecord).toBeTruthy();
    expect(channel.mutationRecords).toBeTruthy();
    expect(channel.type).toBe("email");

    const list = await mon.projects.notificationChannels.list({
      name: `projects/${PROJECT}`,
    });
    const names = (list.data.notificationChannels ?? []).map((c) => c.name);
    expect(names).toContain(channel.name);
  });
});
