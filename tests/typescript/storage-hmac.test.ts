import { Storage } from "@google-cloud/storage";
import { beforeAll, describe, expect, it } from "vitest";

const PROJECT = "local-project";
const SERVICE_ACCOUNT = `gcp-local@${PROJECT}.iam.gserviceaccount.com`;

function newClient(): Storage {
  const host = process.env.GCP_LOCAL_HOST;
  if (!host) throw new Error("GCP_LOCAL_HOST not set");
  process.env.STORAGE_EMULATOR_HOST = `http://${host}`;
  return new Storage({
    projectId: PROJECT,
    apiEndpoint: `http://${host}`,
  });
}

function rawUrl(path: string): string {
  const host = process.env.GCP_LOCAL_HOST;
  if (!host) throw new Error("GCP_LOCAL_HOST not set");
  return `http://${host}${path}`;
}

async function raw(method: string, path: string, body?: unknown) {
  const res = await fetch(rawUrl(path), {
    method,
    headers: { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await res.text();
  return { status: res.status, body: text ? JSON.parse(text) : undefined };
}

describe("storage hmac keys", () => {
  let storage: Storage;
  let accessId = "";

  beforeAll(() => {
    storage = newClient();
  });

  it("creates an HMAC key and returns the secret only at create", async () => {
    const [hmacKey, secret, apiResponse] =
      await storage.createHmacKey(SERVICE_ACCOUNT);
    const md = hmacKey.metadata!;
    expect(md.state).toBe("ACTIVE");
    expect(md.kind).toBe("storage#hmacKeyMetadata");
    expect(md.serviceAccountEmail).toBe(SERVICE_ACCOUNT);
    expect(md.accessId!.length).toBeGreaterThan(0);
    expect(secret!.length).toBeGreaterThan(0);
    expect(apiResponse!.secret).toBe(secret);
    expect(apiResponse!.metadata.accessId).toBe(md.accessId);
    accessId = md.accessId!;
  });

  it("lists keys and fetches metadata without the secret", async () => {
    const [keys] = await storage.getHmacKeys();
    const listed = keys.find((k) => k.metadata.accessId === accessId);
    expect(listed).toBeDefined();
    expect(listed!.metadata.state).toBe("ACTIVE");
    expect(listed!.metadata.serviceAccountEmail).toBe(SERVICE_ACCOUNT);

    const ref = storage.hmacKey(accessId);
    await ref.get();
    expect(ref.metadata.accessId).toBe(accessId);
    expect((ref.metadata as Record<string, unknown>).secret).toBeUndefined();

    const [temp, tempSecret] = await storage.createHmacKey(SERVICE_ACCOUNT);
    const tempId = temp.metadata.accessId!;
    expect(tempSecret!.length).toBeGreaterThan(0);
    await temp.delete();
    const [after] = await storage.getHmacKeys();
    expect(after.find((k) => k.metadata.accessId === tempId)).toBeUndefined();
  });

  it("updates state, deletes the key and then hides it", async () => {
    const hmacKey = storage.hmacKey(accessId);
    await hmacKey.setMetadata({ state: "INACTIVE" });
    expect(hmacKey.metadata.state).toBe("INACTIVE");
    await hmacKey.setMetadata({ state: "ACTIVE" });
    expect(hmacKey.metadata.state).toBe("ACTIVE");

    await hmacKey.delete();
    const [withDeleted] = await storage.getHmacKeys({ showDeletedKeys: true });
    const deleted = withDeleted.find((k) => k.metadata.accessId === accessId);
    expect(deleted).toBeDefined();
    expect(deleted!.metadata.state).toBe("DELETED");

    await expect(hmacKey.get()).rejects.toMatchObject({ code: 404 });
  });

  it("returns the project service account email", async () => {
    const [serviceAccount] = await storage.getServiceAccount();
    expect(serviceAccount.emailAddress).toBe(SERVICE_ACCOUNT);
  });

  it("returns GCP error shapes over raw HTTP", async () => {
    const base = `/storage/v1/projects/${PROJECT}/hmacKeys`;

    const blank = await raw("POST", `${base}?serviceAccountEmail=`);
    expect(blank.status).toBe(400);
    expect(blank.body.error.code).toBe(400);
    expect(blank.body.error.message).toBe("serviceAccountEmail is required");
    expect(blank.body.error.errors[0].reason).toBe("invalidArgument");

    const unknown = "GOOGunknown0000000000000000000000";

    const got = await raw("GET", `${base}/${unknown}`);
    expect(got.status).toBe(404);
    expect(got.body.error.code).toBe(404);
    expect(got.body.error.message).toBe(`No such HMAC key: ${unknown}`);

    const deleted = await raw("DELETE", `${base}/${unknown}`);
    expect(deleted.status).toBe(404);

    const bogus = await raw("PUT", `${base}/${unknown}`, { state: "BOGUS" });
    expect(bogus.status).toBe(400);
  });
});
