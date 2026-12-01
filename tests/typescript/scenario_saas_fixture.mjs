// Tasklytics signup fixture. Spawned by the Cloud Run command mode as a
// Node child process; serves the signup flow at "/" (and "/signup").
//
// Signup flow (POST "/" with JSON body { email, plan, created }):
//   1. Read the JWT signing secret from Secret Manager.
//   2. Write the user document to Firestore.
//   3. Queue the welcome-email task in Cloud Tasks.
//   4. Answer 200 with { ok: true, email }.
//
// The welcome-email body string is a contract with the scenario test; keep
// it byte-exact.

import http from "node:http";
import { google } from "googleapis";
import { Firestore } from "@google-cloud/firestore";

const PROJECT = "local-project";
const SECRET_NAME =
  "projects/local-project/secrets/tasklytics-jwt/versions/latest";
const QUEUE_PARENT =
  "projects/local-project/locations/us-central1/queues/tasklytics-email";

function failStartup(message) {
  console.error(`tasklytics fixture: ${message}`);
  process.exit(2);
}

if (!process.env.PORT) failStartup("PORT is not set");
const port = Number(process.env.PORT);
if (!Number.isInteger(port) || port < 1 || port > 65535) {
  failStartup(`PORT is not a valid port number: ${process.env.PORT}`);
}
if (!process.env.GCP_LOCAL_HOST) failStartup("GCP_LOCAL_HOST is not set");
if (!process.env.TASKLYTICS_EMAIL_URL) {
  failStartup("TASKLYTICS_EMAIL_URL is not set");
}

const rootUrl = `http://${process.env.GCP_LOCAL_HOST}/`;

const secretmanager = google.secretmanager("v1");
secretmanager.context._options = {
  ...secretmanager.context._options,
  rootUrl,
};

const cloudtasks = google.cloudtasks("v2");
cloudtasks.context._options = {
  ...cloudtasks.context._options,
  rootUrl,
};

// FIRESTORE_EMULATOR_HOST is already in the child env, so a plain
// Firestore client points at the emulator.
const firestore = new Firestore({ projectId: PROJECT });

function sendJson(res, status, body) {
  const payload = JSON.stringify(body);
  res.writeHead(status, { "Content-Type": "application/json" });
  res.end(payload);
}

async function signup(res, rawBody) {
  let body;
  try {
    body = JSON.parse(rawBody);
  } catch {
    throw new Error("request body is not valid JSON");
  }
  const { email, plan, created } = body ?? {};
  if (!email || typeof email !== "string") {
    throw new Error("request body is missing email");
  }

  // 1. Read the JWT signing secret. A non-2xx result rejects the promise.
  await secretmanager.projects.secrets.versions.access({ name: SECRET_NAME });

  // 2. Write the user document.
  await firestore.collection("users").doc(email).set({ email, plan, created });

  // 3. Queue the welcome-email task. The body string is a contract.
  await cloudtasks.projects.locations.queues.tasks.create({
    parent: QUEUE_PARENT,
    requestBody: {
      task: {
        httpRequest: {
          url: process.env.TASKLYTICS_EMAIL_URL,
          httpMethod: "POST",
          body: Buffer.from(`Welcome to Tasklytics, ${email}!`).toString("base64"),
        },
      },
    },
  });

  sendJson(res, 200, { ok: true, email });
}

function handleRequest(req, res) {
  if (req.method !== "POST") {
    sendJson(res, 405, { error: "method not allowed" });
    return;
  }
  const path = (req.url ?? "/").split("?")[0];
  if (path !== "/" && path !== "/signup") {
    sendJson(res, 404, { error: "not found" });
    return;
  }

  let raw = "";
  req.on("data", (chunk) => {
    raw += chunk;
  });
  req.on("end", () => {
    signup(res, raw).catch((err) => {
      const message = err instanceof Error ? err.message : String(err);
      sendJson(res, 500, { error: message });
    });
  });
  req.on("error", (err) => {
    const message = err instanceof Error ? err.message : String(err);
    sendJson(res, 500, { error: message });
  });
}

const server = http.createServer(handleRequest);

server.on("error", (err) => {
  console.error(`tasklytics fixture: server error: ${err.message}`);
  process.exit(2);
});

async function shutdown() {
  server.close();
  try {
    await firestore.terminate();
  } catch {
    // Best effort: the emulator kills the child on service delete.
  }
  process.exit(0);
}

process.on("SIGINT", shutdown);
process.on("SIGTERM", shutdown);

server.listen(port, "127.0.0.1");
