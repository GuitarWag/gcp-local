import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { v2 } from "@google-cloud/run";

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

let jobsClient: v2.JobsClient;
let executionsClient: v2.ExecutionsClient;
let tasksClient: v2.TasksClient;

beforeAll(() => {
  const { host, port } = hostPort();
  const common = {
    projectId: PROJECT,
    apiEndpoint: host,
    port,
    fallback: "rest" as const,
    protocol: "http",
    auth: stubAuth as any,
  } as any;
  jobsClient = new v2.JobsClient(common);
  executionsClient = new v2.ExecutionsClient(common);
  tasksClient = new v2.TasksClient(common);
});

afterAll(async () => {
  await jobsClient.close();
  await executionsClient.close();
  await tasksClient.close();
});

function jobName(id: string): string {
  return `${PARENT}/jobs/${id}`;
}

function executionName(jobID: string, execID: string): string {
  return `${jobName(jobID)}/executions/${execID}`;
}

function jobBody(template: any) {
  return {
    template: {
      taskCount: 1,
      template: {
        timeout: { seconds: 5 } as any,
        maxRetries: 0,
        containers: [{ name: "ts-container", command: ["sh", "-c", "exit 0"], env: [{ name: "SMOKE", value: "1" }] }],
        ...template,
      },
    },
  };
}

describe("cloudrun jobs", () => {
  it("creates a job, runs it to completion and reports the Execution", async () => {
    const [createOp] = await jobsClient.createJob({
      parent: PARENT,
      jobId: "ts-success",
      job: jobBody({}),
    } as any);
    const [job] = (await createOp.promise()) as any;
    expect(job.name).toBe(jobName("ts-success"));
    expect(job.template.taskCount).toBe(1);

    const [runOp] = await jobsClient.runJob({ name: jobName("ts-success") } as any);
    const [execution] = (await runOp.promise()) as any;
    expect(execution.name).toMatch(/^projects\/local-project\/locations\/us-central1\/jobs\/ts-success\/executions\//);
    expect(execution.job).toBe(jobName("ts-success"));
    expect(execution.taskCount).toBe(1);
    expect(execution.getFullName?.() ?? execution.name).toBeTruthy();
  });

  it("lists executions, gets one, and checks counts and the Ready condition", async () => {
    const list: any[] = [];
    for await (const exec of executionsClient.listExecutionsAsync({ parent: jobName("ts-success") } as any)) {
      list.push(exec);
    }
    const execution = list[0];
    expect(execution.name).toBeTruthy();
    expect(execution.taskCount).toBe(1);
    expect(execution.succeededCount).toBe(1);
    expect(execution.failedCount ?? 0).toBe(0);
    expect(execution.conditions?.[0]?.state).toMatch(/SUCCEEDED|RECONCILING|PENDING/);

    const [got] = await executionsClient.getExecution({ name: execution.name } as any);
    expect(got.name).toBe(execution.name);
    expect(got.succeededCount).toBe(1);

    const [gotJob] = await jobsClient.getJob({ name: jobName("ts-success") } as any);
    expect(gotJob.executionCount).toBe(1);
    expect(gotJob.latestCreatedExecution?.name).toBe(execution.name);
  });

  it("lists tasks, gets one, and checks index and lastAttemptResult", async () => {
    const list: any[] = [];
    for await (const exec of executionsClient.listExecutionsAsync({ parent: jobName("ts-success") } as any)) {
      list.push(exec);
    }
    const execution = list[0];

    const tasks: any[] = [];
    for await (const task of tasksClient.listTasksAsync({ parent: execution.name } as any)) {
      tasks.push(task);
    }
    expect(tasks).toHaveLength(1);
    const task = tasks[0];
    expect(task.index).toBe(0);
    expect(task.job).toBe(jobName("ts-success"));
    expect(task.execution).toBe(execution.name);

    const [got] = await tasksClient.getTask({ name: task.name } as any);
    expect(got.name).toBe(task.name);
    expect(got.index).toBe(0);
    expect(got.lastAttemptResult).toBeTruthy();
    expect(got.lastAttemptResult.exitCode ?? 0).toBe(0);
  });

  it("fails a job with a non-zero exit and reports the failure", async () => {
    const [createOp] = await jobsClient.createJob({
      parent: PARENT,
      jobId: "ts-failed",
      job: jobBody({ containers: [{ name: "ts-container", command: ["sh", "-c", "exit 3"] }] }),
    } as any);
    await createOp.promise();

    const [runOp] = await jobsClient.runJob({ name: jobName("ts-failed") } as any);
    const [execution] = (await runOp.promise()) as any;
    expect(execution.name).toBeTruthy();
    expect(execution.failedCount).toBe(1);

    const tasks: any[] = [];
    for await (const task of tasksClient.listTasksAsync({ parent: execution.name } as any)) {
      tasks.push(task);
    }
    expect(tasks).toHaveLength(1);
    expect(tasks[0].lastAttemptResult?.exitCode).toBe(3);
  });

  it("cancels a running execution and reports the cancellation", async () => {
    const [createOp] = await jobsClient.createJob({
      parent: PARENT,
      jobId: "ts-cancel",
      job: jobBody({ containers: [{ name: "ts-container", command: ["sleep", "30"] }] }),
    } as any);
    await createOp.promise();

    const [runOp] = await jobsClient.runJob({ name: jobName("ts-cancel") } as any);
    expect(runOp.done).toBe(false);

    let cancelTarget = "";
    for await (const exec of executionsClient.listExecutionsAsync({ parent: jobName("ts-cancel") } as any)) {
      cancelTarget = exec.name;
      break;
    }
    expect(cancelTarget).toBeTruthy();

    const [cancelOp] = await executionsClient.cancelExecution({
      name: cancelTarget,
    } as any);
    const [execution] = (await cancelOp.promise()) as any;
    expect(execution.name).toBeTruthy();
    expect(execution.cancelledCount ?? 0).toBeGreaterThanOrEqual(1);

    const [got] = await executionsClient.getExecution({ name: execution.name } as any);
    expect(got.cancelledCount).toBe(1);
    expect(got.conditions ?? []).toHaveLength(0);

    await expect(
      executionsClient.cancelExecution({ name: execution.name } as any)
    ).rejects.toThrow(/already in terminal state/i);
  });

  it("deletes the job and confirms it is gone", async () => {
    const [deleteOp] = await jobsClient.deleteJob({ name: jobName("ts-success") } as any);
    await deleteOp.promise();

    await expect(jobsClient.getJob({ name: jobName("ts-success") } as any)).rejects.toThrow();
  });
});

