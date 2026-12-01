// README — Tasklytics, a small SaaS backend (fictional company).
//
// Tasklytics is a small SaaS backend. A CI job drives it the way a user does:
// a Cloud Run service in command mode answers /signup; the handler reads a
// JWT signing secret from Secret Manager, writes the user to Firestore, and
// queues a welcome-email task in Cloud Tasks.
//
// Services used:
//   1. Cloud Run (command mode) — hosts the signup handler (the fixture).
//   2. Secret Manager — stores the JWT signing secret ("tasklytics-jwt").
//   3. Firestore — stores the user document (users/<email>).
//   4. Cloud Tasks — queues the welcome-email task ("tasklytics-email").
//
// One test runs the whole flow against the emulator: it creates the fixture
// with the real SDK clients, invokes the Cloud Run service over the v2
// invoke path, then asserts the Firestore user document and the delivered
// welcome email.

import { createServer, type Server } from "node:http";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import { Firestore } from "@google-cloud/firestore";
import { google } from "googleapis";
import type { cloudtasks_v2, run_v2, secretmanager_v1 } from "googleapis";
import { afterAll, beforeAll, describe, expect, it } from "vitest";

const PROJECT = "local-project";
const LOCATION = "us-central1";
const SECRET = "tasklytics-jwt";
const QUEUE = "tasklytics-email";
const SERVICE = "tasklytics-signup";
const COLLECTION = "users";
const JWT_KEY = "tasklytics-dev-jwt-key"; // bytes the fixture must read back
const EMAIL = "signup-user@tasklytics.example.com";
const PLAN = "pro";

function host(): string {
  const h = process.env.GCP_LOCAL_HOST;
  if (!h) throw new Error("GCP_LOCAL_HOST not set");
  return h;
}

const fixturePath = join(
  dirname(fileURLToPath(import.meta.url)),
  "scenario_saas_fixture.mjs",
);

type Run = run_v2.Run;
type Cloudtasks = cloudtasks_v2.Cloudtasks;
type Secretmanager = secretmanager_v1.Secretmanager;

let run: Run;
let cloudtasks: Cloudtasks;
let secretmanager: Secretmanager;
let fs: Firestore;
let receiver: Server;
let emailUrl: string;
let received: string[];

beforeAll(async () => {
  process.env.FIRESTORE_EMULATOR_HOST = host();
  fs = new Firestore({ projectId: PROJECT });

  run = google.run("v2") as Run;
  run.context._options.rootUrl = `http://${host()}/`;
  secretmanager = google.secretmanager("v1") as Secretmanager;
  secretmanager.context._options.rootUrl = `http://${host()}/`;
  cloudtasks = google.cloudtasks("v2") as Cloudtasks;
  cloudtasks.context._options.rootUrl = `http://${host()}/`;

  received = [];
  receiver = createServer((req, res) => {
    const chunks: Buffer[] = [];
    req.on("data", (c) => chunks.push(c));
    req.on("end", () => {
      received.push(Buffer.concat(chunks).toString());
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end();
    });
  });
  await new Promise<void>((resolve) =>
    receiver.listen(0, "127.0.0.1", () => resolve()),
  );
  const addr = receiver.address();
  if (!addr || typeof addr === "string") throw new Error("no port");
  emailUrl = `http://127.0.0.1:${addr.port}`;
});

afterAll(async () => {
  // Delete the Cloud Run service; this kills the fixture child process.
  try {
    await run.projects.locations.services.delete({
      name: `projects/${PROJECT}/locations/${LOCATION}/services/${SERVICE}`,
    });
  } catch {
    // setup may have failed before the service existed
  }
  delete run.context._options.rootUrl;
  delete secretmanager.context._options.rootUrl;
  delete cloudtasks.context._options.rootUrl;
  receiver.close();
  await fs.terminate();
});

async function waitFor(cond: () => boolean, timeoutMs = 5000): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  while (!cond()) {
    if (Date.now() > deadline) throw new Error("timed out waiting for the email receiver");
    await new Promise((r) => setTimeout(r, 20));
  }
}

describe("Tasklytics SaaS scenario", () => {
  it(
    "signup handler reads secret, writes user, queues welcome email",
    async () => {
      const created = new Date().toISOString();

      // Secret: the handler reads this JWT signing secret.
      await secretmanager.projects.secrets.create({
        parent: `projects/${PROJECT}`,
        secretId: SECRET,
        requestBody: {},
      });
      await secretmanager.projects.secrets.addVersion({
        parent: `projects/${PROJECT}/secrets/${SECRET}`,
        requestBody: {
          payload: { data: Buffer.from(JWT_KEY).toString("base64") },
        },
      });

      // Queue: the welcome-email task lives here.
      await cloudtasks.projects.locations.queues.create({
        parent: `projects/${PROJECT}/locations/${LOCATION}`,
        requestBody: { name: QUEUE },
      });

      // Cloud Run service in command mode: the fixture process answers /.
      await run.projects.locations.services.create({
        parent: `projects/${PROJECT}/locations/${LOCATION}`,
        requestBody: {
          name: SERVICE,
          command: ["node", fixturePath],
          env: {
            TASKLYTICS_EMAIL_URL: emailUrl,
            GCP_LOCAL_HOST: host(),
            FIRESTORE_EMULATOR_HOST: host(),
          },
        },
      });

      // Invoke via the v2 invoke path — the documented exception (the real
      // run/v2 discovery doc has no invoke method).
      const invokeRes = await fetch(
        `http://${host()}/v2/projects/${PROJECT}/locations/${LOCATION}/services/${SERVICE}/invoke`,
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ email: EMAIL, plan: PLAN, created }),
        },
      );
      expect(invokeRes.status).toBe(200);

      // The user document is written to Firestore.
      const snap = await fs.collection(COLLECTION).doc(EMAIL).get();
      expect(snap.exists).toBe(true);
      const data = snap.data() ?? {};
      expect(data.email).toBe(EMAIL);
      expect(data.plan).toBe(PLAN);
      expect(data.created).toBe(created);

      // The welcome-email task is dispatched to the the email receiver.
      // Real Cloud Tasks removes a task from the queue once it is delivered
      // (matching the emulator), so the queued task is no longer observable
      // via tasks.get by the time the invoke returns and the queue listing
      // is empty. The observable delivery is the receiver's recorded POST.
      await waitFor(() => received.length === 1);
      expect(received).toEqual([`Welcome to Tasklytics, ${EMAIL}!`]);
    },
    60000,
  );
});
