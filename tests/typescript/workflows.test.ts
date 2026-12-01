import { createServer, type Server } from "node:http";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { v1 } from "@google-cloud/workflows";

const PROJECT = "local-project";
const LOCATION = "us-central1";

// google-auth-library demands ADC unless handed a stub; the emulator never
// checks auth headers.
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

let workflows: v1.WorkflowsClient;
let executions: v1.ExecutionsClient;

beforeAll(() => {
  const { host, port } = hostPort();
  const opts = {
    projectId: PROJECT,
    apiEndpoint: host,
    port,
    fallback: "rest" as const,
    protocol: "http",
    auth: stubAuth as any,
  };
  workflows = new v1.WorkflowsClient(opts as any);
  executions = new v1.ExecutionsClient(opts as any);
});

afterAll(async () => {
  await workflows.close();
  await executions.close();
});

function startNodeServer(handler: (req: any, res: any) => void): Promise<{ server: Server; port: number }> {
  const server = createServer(handler);
  return new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address();
      const port = addr && typeof addr !== "string" ? addr.port : 0;
      resolve({ server, port });
    });
  });
}

function stopNodeServer(server: Server): void {
  // Destroy any pending response first so close() does not wait on it.
  (server as any).closeAllConnections?.();
  server.close();
}

async function deployWorkflow(workflowId: string, source: string) {
  const [op] = await workflows.createWorkflow({
    parent: `projects/${PROJECT}/locations/${LOCATION}`,
    workflowId,
    workflow: { sourceContents: source },
  });
  const [wf] = (await op.promise()) as any;
  expect(wf).toBeDefined();
  return wf;
}

async function pollToTerminal(name: string, deadlineMs = 20000) {
  const deadline = Date.now() + deadlineMs;
  let latest: any;
  while (Date.now() < deadline) {
    const [polled] = await executions.getExecution({ name });
    latest = polled;
    if (["SUCCEEDED", "FAILED", "CANCELLED"].includes(polled.state as string)) {
      return polled;
    }
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error(`execution ${name} did not reach a terminal state in time (last: ${latest?.state})`);
}

const TRIVIAL_SOURCE = [
  "main:",
  "  params: [args]",
  "  steps:",
  "    - ret:",
  "        return: ${args.input}",
  "",
].join("\n");

// One page of a list call. autoPaginate: false keeps the SDK from
// aggregating every page, so the page cap stays observable.
async function listPage(request: Record<string, unknown>): Promise<{
  items: any[];
  nextPageToken?: string;
}> {
  const [items, , resp] = (await executions.listExecutions(request as any, {
    autoPaginate: false,
  } as any)) as any[];
  return { items, nextPageToken: resp?.nextPageToken };
}

async function createTrivialExecution(workflowId: string, label: string) {
  const [created] = await executions.createExecution({
    parent: `projects/${PROJECT}/locations/${LOCATION}/workflows/${workflowId}`,
    execution: { argument: JSON.stringify({ input: label }) },
  });
  return created;
}

describe("workflows executions", () => {
  it("deploys a workflow and runs it to SUCCEEDED", async () => {
    // The emulator's http.get sends a lowercase method, so the handler
    // accepts any method.
    const { server, port } = await startNodeServer((req, res) => {
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ word: "hello", count: 7 }));
    });
    try {
      const source = [
        "main:",
        "  params: [args]",
        "  steps:",
        "    - init:",
        "        assign:",
        "          - greeting: \"hi ${args.name}\"",
        "    - fetch:",
        "        call: http.get",
        "        result: resp",
        "        args:",
        "          url: \"${args.base}/greet\"",
        "    - loop:",
        "        for:",
        "          value: i",
        "          in: ${range(1, args.limit)}",
        "          steps:",
        "            - step:",
        "                assign:",
        "                  - last: ${i}",
        "    - check:",
        "        switch:",
        "          - condition: \"${resp.code} == 200\"",
        "            return: \"${greeting} (${resp.body.word}) last=${last}\"",
        "          - condition: \"${true}\"",
        "            return: \"unexpected ${resp.code}\"",
        "",
      ].join("\n");
      const wf = await deployWorkflow("ts-happy", source);
      expect(wf.name).toBe(`projects/${PROJECT}/locations/${LOCATION}/workflows/ts-happy`);
      expect(wf.state).toBe(1); // ACTIVE
      expect(wf.revisionId).toMatch(/^[0-9]{6}-[0-9a-z]{3}$/);

      const [created] = await executions.createExecution({
        parent: `projects/${PROJECT}/locations/${LOCATION}/workflows/ts-happy`,
        execution: {
          argument: JSON.stringify({ base: `http://127.0.0.1:${port}`, name: "world", limit: 3 }),
        },
      });
      expect(created.name).toMatch(/^projects\/local-project\/locations\/us-central1\/workflows\/ts-happy\/executions\//);

      const final = await pollToTerminal(created.name!);
      expect(final.state).toBe("SUCCEEDED");
      expect(final.result).toBeDefined();
      expect(JSON.parse(final.result!)).toBe("hi world (hello) last=2");
      expect(final.error).toBeFalsy();
      expect(final.workflowRevisionId).toBeTruthy();
    } finally {
      stopNodeServer(server);
    }
  }, 60000);

  it("list and get views: BASIC default vs FULL", async () => {
    await deployWorkflow("ts-views", TRIVIAL_SOURCE);

    const names: string[] = [];
    for (let i = 0; i < 3; i++) {
      const [exec] = await executions.createExecution({
        parent: `projects/${PROJECT}/locations/${LOCATION}/workflows/ts-views`,
        execution: { argument: JSON.stringify({ input: `exec-${i}` }) },
      });
      names.push(exec.name!);
    }
    for (const name of names) {
      const final = await pollToTerminal(name);
      expect(final.state).toBe("SUCCEEDED");
    }

    // Default list view is BASIC: the six-field projection carries no
    // argument/result payload.
    const [list] = await executions.listExecutions({
      parent: `projects/${PROJECT}/locations/${LOCATION}/workflows/ts-views`,
    });
    expect(list.length).toBeGreaterThanOrEqual(3);
    const basic = list[0];
    // Newest first: the first listed execution is the most recently created one.
    expect(basic.name).toBe(names[2]);
    expect(basic.state).toBe("SUCCEEDED");
    expect(basic.argument).toBe("");
    expect(basic.result).toBe("");
    expect(basic.error).toBeFalsy();
    expect(basic.workflowRevisionId).toBeTruthy();
    expect(basic.duration).toBeDefined();

    const [fullList] = await executions.listExecutions({
      parent: `projects/${PROJECT}/locations/${LOCATION}/workflows/ts-views`,
      view: "FULL",
    });
    const full = fullList[0];
    expect(full.name).toBe(names[2]);
    expect(full.argument).toBeTruthy();
    expect(full.result).toBeTruthy();

    const [one] = await executions.getExecution({
      name: names[0],
      view: "FULL",
    });
    expect(one.name).toBe(names[0]);
    expect(one.argument).toBe(JSON.stringify({ input: "exec-0" }));
    expect(one.result).toBe(JSON.stringify("exec-0"));
    expect(one.state).toBe("SUCCEEDED");
  }, 60000);

  it("cancels a long-running execution to CANCELLED", async () => {
    let requestArrived = false;
    const { server, port } = await startNodeServer((req, res) => {
      requestArrived = true;
      // Hold the response so the execution stays ACTIVE.
      setTimeout(() => {
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end("{}");
      }, 3000);
    });
    try {
      const source = [
        "main:",
        "  steps:",
        "    - fetch:",
        "        call: http.get",
        "        args:",
        `          url: http://127.0.0.1:${port}/slow`,
        "        result: response",
        "    - ret:",
        "        return: ${response.body}",
        "",
      ].join("\n");
      await deployWorkflow("ts-cancel", source);

      const [created] = await executions.createExecution({
        parent: `projects/${PROJECT}/locations/${LOCATION}/workflows/ts-cancel`,
        execution: { argument: JSON.stringify({ input: "hold" }) },
      });

      // Wait until the runner is actually blocked in the HTTP call, then cancel.
      const waitDeadline = Date.now() + 15000;
      let inFlight = false;
      while (Date.now() < waitDeadline) {
        const [polled] = await executions.getExecution({ name: created.name! });
        if (polled.state === "SUCCEEDED" || polled.state === "FAILED") {
          throw new Error(`execution reached ${polled.state} before cancel (expected ACTIVE)`);
        }
        if (requestArrived && polled.state === "ACTIVE") {
          inFlight = true;
          break;
        }
        await new Promise((r) => setTimeout(r, 50));
      }
      expect(inFlight).toBe(true);

      const [cancelled] = await executions.cancelExecution({ name: created.name! });
      expect(cancelled.state).toBe("CANCELLED");

      const [final] = await executions.getExecution({ name: created.name! });
      expect(final.state).toBe("CANCELLED");
      const payload = JSON.parse(final.error?.payload ?? "{}");
      expect(payload.tags).toContain("Cancelled");
      expect(payload.message).toBe("execution cancelled");
    } finally {
      stopNodeServer(server);
    }
  }, 60000);

  it("fails an unsupported construct with the construct named in the payload", async () => {
    const source = [
      "main:",
      "  steps:",
      "    - unsupported:",
      "        call: googleapis.foo.bar",
      "",
    ].join("\n");
    await deployWorkflow("ts-unsupported", source);

    const [created] = await executions.createExecution({
      parent: `projects/${PROJECT}/locations/${LOCATION}/workflows/ts-unsupported`,
      execution: { argument: JSON.stringify({ input: "x" }) },
    });
    const final = await pollToTerminal(created.name!);
    expect(final.state).toBe("FAILED");
    const payload = JSON.parse(final.error?.payload ?? "{}");
    expect(payload.tags).toContain("ExecutionError");
    expect(payload.message).toContain("unsupported construct");
    expect(payload.message).toContain("googleapis.foo.bar");
  }, 60000);

  it("default and FULL list views cap pageSize at 100", async () => {
    await deployWorkflow("ts-cap-100", TRIVIAL_SOURCE);

    for (let i = 0; i < 105; i++) {
      await createTrivialExecution("ts-cap-100", `cap-${i}`);
    }

    // Default view, no pageSize: the default cap of 100 bounds the page.
    const defaultPage = await listPage({
      parent: `projects/${PROJECT}/locations/${LOCATION}/workflows/ts-cap-100`,
    });
    expect(defaultPage.items.length).toBeLessThanOrEqual(100);
    expect(defaultPage.nextPageToken).toBeTruthy();

    // FULL view: cap is 100, values above it are coerced down.
    const fullPage = await listPage({
      parent: `projects/${PROJECT}/locations/${LOCATION}/workflows/ts-cap-100`,
      view: "FULL",
      pageSize: 500,
    });
    expect(fullPage.items.length).toBe(100);
    expect(fullPage.nextPageToken).toBeTruthy();

    // The remainder rides the token; the last page carries no token.
    const restPage = await listPage({
      parent: `projects/${PROJECT}/locations/${LOCATION}/workflows/ts-cap-100`,
      view: "FULL",
      pageSize: 500,
      pageToken: fullPage.nextPageToken,
    });
    expect(restPage.items.length).toBe(5);
    expect(restPage.nextPageToken).toBeFalsy();
  }, 180000);

  it("BASIC list view caps pageSize at 1000", async () => {
    await deployWorkflow("ts-cap-1000", TRIVIAL_SOURCE);

    for (let i = 0; i < 1001; i++) {
      await createTrivialExecution("ts-cap-1000", `cap-${i}`);
    }

    // BASIC view: cap is 1000, values above it are coerced down.
    const basicPage = await listPage({
      parent: `projects/${PROJECT}/locations/${LOCATION}/workflows/ts-cap-1000`,
      view: "BASIC",
      pageSize: 2000,
    });
    expect(basicPage.items.length).toBe(1000);
    expect(basicPage.nextPageToken).toBeTruthy();

    const restPage = await listPage({
      parent: `projects/${PROJECT}/locations/${LOCATION}/workflows/ts-cap-1000`,
      view: "BASIC",
      pageSize: 2000,
      pageToken: basicPage.nextPageToken,
    });
    expect(restPage.items.length).toBe(1);
    expect(restPage.nextPageToken).toBeFalsy();
  }, 300000);
});
