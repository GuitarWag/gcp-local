import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { v2 } from "@google-cloud/functions";

const PROJECT = "local-project";
const LOCATION = "us-central1";
const PARENT = `projects/${PROJECT}/locations/${LOCATION}`;

// The emulator never checks auth headers; the stub stops the SDK from
// demanding ADC.
const stubAuth = {
  getRequestHeaders: async () => ({}),
  fetch: (url: string, init?: RequestInit) => fetch(url, init),
};

function hostPort(): { host: string; port: string } {
  const h = process.env.GCP_LOCAL_HOST;
  if (!h) throw new Error("GCP_LOCAL_HOST not set");
  const [host, port] = h.split(":");
  if (!host || !port) throw new Error(`GCP_LOCAL_HOST must be host:port, got ${h}`);
  return { host, port };
}

let client: v2.FunctionServiceClient;

beforeAll(() => {
  const { host, port } = hostPort();
  client = new v2.FunctionServiceClient({
    projectId: PROJECT,
    apiEndpoint: host,
    port,
    fallback: "rest" as const,
    protocol: "http",
    auth: stubAuth as any,
  } as any);
});

afterAll(async () => {
  await client.close();
});

function functionName(id: string): string {
  return `${PARENT}/functions/${id}`;
}

function functionBody(id: string) {
  return {
    name: functionName(id),
    description: "typescript test",
    buildConfig: { runtime: "nodejs20", entryPoint: "hello" },
  };
}

describe("functions v2", () => {
  it("creates a function and polls the operation to done", async () => {
    const [op] = await client.createFunction({
      parent: PARENT,
      function: functionBody("ts-create"),
    } as any);
    expect(op.name).toMatch(/^projects\/local-project\/locations\/us-central1\/operations\//);
    const [result] = (await op.promise()) as any;
    expect(result.name).toBe(functionName("ts-create"));
  });

  it("updates a function with an update mask", async () => {
    const [op] = await client.createFunction({
      parent: PARENT,
      function: functionBody("ts-patch"),
    } as any);
    await op.promise();

    const [updateOp] = await client.updateFunction({
      function: { name: functionName("ts-patch"), description: "patched description" },
      updateMask: { paths: ["description"] },
    } as any);
    const [result] = (await updateOp.promise()) as any;
    expect(result.description).toBe("patched description");

    const [got] = await client.getFunction({ name: functionName("ts-patch") } as any);
    expect(got.description).toBe("patched description");
  });

  it("gets and lists the recorded operations", async () => {
    const seen: any[] = [];
    for await (const op of client.listOperationsAsync({ name: PARENT } as any)) {
      seen.push(op);
    }
    expect(seen.length).toBeGreaterThan(0);
    const first = seen[0];
    const [op] = await client.getOperation({ name: first.name });
    expect(op.name).toBe(first.name);
    expect(op.done).toBe(true);
  });

  it("lists supported locations", async () => {
    const names: string[] = [];
    for await (const loc of client.listLocationsAsync({ name: `projects/${PROJECT}` } as any)) {
      names.push(loc.name as string);
    }
    expect(names).toContain(PARENT);
  });

  it("lists supported runtimes", async () => {
    const [resp] = await client.listRuntimes({ parent: PARENT } as any);
    const names = (resp.runtimes ?? []).map((rt: any) => rt.name);
    expect(names).toContain("nodejs20");
    expect(names).toContain("python312");
    expect(names).toContain("go1.22");
    expect(names).toContain("java21");
  });

  it("generates an upload URL and accepts a zip PUT", async () => {
    const [resp] = await client.generateUploadUrl({ parent: PARENT } as any);
    expect(resp.uploadUrl).toBeTruthy();
    expect(resp.storageSource?.bucket).toBe("functions-sources");

    const zipBytes = Buffer.from("PK\x03\x04fake-zip-content");
    const put = await fetch(resp.uploadUrl as string, {
      method: "PUT",
      headers: { "Content-Type": "application/zip" },
      body: zipBytes,
    });
    expect(put.status).toBe(200);
  });
});
