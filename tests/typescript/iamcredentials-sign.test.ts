import { describe, expect, it } from "vitest";
import { IAMCredentialsClient } from "@google-cloud/iam-credentials";

const PROJECT = "local-project";
const SERVICE_ACCOUNT = "test@x.iam.gserviceaccount.com";
const NAME = `projects/-/serviceAccounts/${SERVICE_ACCOUNT}`;
const KEY_ID = "gcp-local-key-1";

function host(): string {
  const h = process.env.GCP_LOCAL_HOST;
  if (!h) throw new Error("GCP_LOCAL_HOST not set");
  return h;
}

// iamcredentials is served over plain HTTP — the default gRPC transport cannot
// reach it, so the client uses the REST fallback with an anonymous auth object.
// The fallback transport hands gaxios-shaped parameters to auth.fetch(); strip the
// gaxios-only options before delegating to Node's native fetch. Error bodies are
// captured on the way through so tests can assert what the server actually sent.
function newClient() {
  const h = host();
  const port = Number(h.split(":").pop());
  const errorBodies: Array<{ status: number; body: unknown }> = [];
  const anonAuth = {
    async fetch(url: string, init?: Record<string, unknown>) {
      const { responseType: _responseType, validateStatus: _validateStatus, agent: _agent, ...rest } = init ?? {};
      const res = await fetch(url, rest as RequestInit);
      if (!res.ok) {
        const text = await res.clone().text();
        let body: unknown;
        try {
          body = JSON.parse(text);
        } catch {
          body = text;
        }
        errorBodies.push({ status: res.status, body });
      }
      return res;
    },
    async getClient() {
      return anonAuth;
    },
  };
  const c = new IAMCredentialsClient({
    apiEndpoint: h,
    port,
    protocol: "http",
    fallback: "rest",
    projectId: PROJECT,
    auth: anonAuth as never,
  });
  return { c, errorBodies };
}

describe("iamcredentials SDK (REST fallback)", () => {
  it("signJwt round-trips a compact RS256 JWT", async () => {
    const payload = '{"sub":"user@example.com","iat":313435}';
    const { c } = newClient();

    const [response] = await c.signJwt({ name: NAME, payload });

    expect(response?.keyId).toBe(KEY_ID);
    const parts = (response?.signedJwt ?? "").split(".");
    expect(parts).toHaveLength(3);

    const header = JSON.parse(Buffer.from(parts[0], "base64url").toString("utf8"));
    expect(header.kid).toBe(KEY_ID);
    expect(header.alg).toBe("RS256");

    // The payload is signed byte-for-byte, never re-serialized.
    const decoded = Buffer.from(parts[1], "base64url").toString("utf8");
    expect(decoded).toBe(payload);
  });

  it("signBlob returns a signature over the payload", async () => {
    const { c } = newClient();

    const [response] = await c.signBlob({
      name: NAME,
      payload: Buffer.from("top secret payload").toString("base64"),
    });

    expect(response?.keyId).toBe(KEY_ID);
    const raw = response?.signedBlob;
    const bytes = raw instanceof Uint8Array ? Buffer.from(raw) : Buffer.from(String(raw), "base64");
    expect(bytes.length).toBeGreaterThan(0);
  });

  it("rejects an exp in the past with 400 INVALID_ARGUMENT", async () => {
    const { c, errorBodies } = newClient();
    const exp = Math.floor(Date.now() / 1000) - 3600;

    const err = await c.signJwt({ name: NAME, payload: `{"sub":"user@example.com","exp":${exp}}` }).then(
      () => undefined,
      (e: unknown) => e,
    );

    expect(err).toBeDefined();
    const got = err as { code?: number; httpStatusCode?: number; message?: string };
    expect(got.code).toBe(3);
    expect(got.httpStatusCode).toBe(400);

    const captured = errorBodies.at(-1);
    expect(captured?.status).toBe(400);
    expect((captured?.body as { error?: { status?: string } })?.error?.status).toBe("INVALID_ARGUMENT");
  });

  it("rejects an exp more than 12 hours in the future with 400 INVALID_ARGUMENT", async () => {
    const { c, errorBodies } = newClient();
    const exp = Math.floor(Date.now() / 1000) + 13 * 3600;

    const err = await c.signJwt({ name: NAME, payload: `{"sub":"user@example.com","exp":${exp}}` }).then(
      () => undefined,
      (e: unknown) => e,
    );

    expect(err).toBeDefined();
    const got = err as { code?: number; httpStatusCode?: number; message?: string };
    expect(got.code).toBe(3);
    expect(got.httpStatusCode).toBe(400);

    const captured = errorBodies.at(-1);
    expect(captured?.status).toBe(400);
    expect((captured?.body as { error?: { status?: string } })?.error?.status).toBe("INVALID_ARGUMENT");
  });

  it("rejects an empty signBlob payload with 400 INVALID_ARGUMENT", async () => {
    const { c, errorBodies } = newClient();

    const err = await c.signBlob({ name: NAME, payload: "" }).then(
      () => undefined,
      (e: unknown) => e,
    );

    expect(err).toBeDefined();
    const got = err as { code?: number; httpStatusCode?: number; message?: string };
    expect(got.code).toBe(3);
    expect(got.httpStatusCode).toBe(400);

    const captured = errorBodies.at(-1);
    expect(captured?.status).toBe(400);
    expect((captured?.body as { error?: { status?: string } })?.error?.status).toBe("INVALID_ARGUMENT");
  });
});
