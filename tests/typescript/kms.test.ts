import { constants, createPublicKey, publicEncrypt, verify } from "node:crypto";
import { describe, expect, it } from "vitest";
import { KeyManagementServiceClient } from "@google-cloud/kms";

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

function newKmsClient(): KeyManagementServiceClient {
  const h = process.env.GCP_LOCAL_HOST; // "localhost:PORT"
  if (!h) throw new Error("GCP_LOCAL_HOST not set");
  const [servicePath, portStr] = h.split(":");
  return new KeyManagementServiceClient({
    fallback: true,
    projectId: "local-project",
    servicePath,
    port: Number(portStr),
    protocol: "http",
    auth: { getClient: async () => ({}), fetch: (url, init = {}) => fetch(url, init) },
  });
}

const SDK_PARENT = `projects/${PROJECT}/locations/us-central1`;

async function createMacVersion(ringId: string, keyId: string) {
  const client = newKmsClient();
  const [ring] = await client.createKeyRing({ parent: SDK_PARENT, keyRingId: ringId });
  const [key] = await client.createCryptoKey({
    parent: ring.name,
    cryptoKeyId: keyId,
    cryptoKey: { purpose: "MAC" },
  });
  const [version] = await client.createCryptoKeyVersion({
    parent: key.name,
    cryptoKeyVersion: { algorithm: "HMAC_SHA256" },
  });
  return { client, key, version };
}

function base(): string {
  return `http://${host()}/v1/projects/${PROJECT}/locations/us/keyRings`;
}

describe("kms", () => {
  it("encrypt and decrypt round-trip", async () => {
    expect((await j("POST", `${base()}?keyRingId=ts-ring`)).status).toBe(200);
    expect((await j("POST", `${base()}/ts-ring/cryptoKeys?cryptoKeyId=k`, { purpose: "ENCRYPT_DECRYPT" })).status).toBe(200);

    const plain = Buffer.from("hello kms ts").toString("base64");
    const enc = await j("POST", `${base()}/ts-ring/cryptoKeys/k:encrypt`, { plaintext: plain });
    expect(enc.status).toBe(200);
    const ct: string = enc.body.ciphertext;
    expect(ct).toBeTruthy();

    const dec = await j("POST", `${base()}/ts-ring/cryptoKeys/k:decrypt`, { ciphertext: ct });
    expect(dec.status).toBe(200);
    expect(Buffer.from(dec.body.plaintext, "base64").toString()).toBe("hello kms ts");
  });

  it("rejects tampered ciphertext", async () => {
    expect((await j("POST", `${base()}?keyRingId=ts-tamper`)).status).toBe(200);
    expect((await j("POST", `${base()}/ts-tamper/cryptoKeys?cryptoKeyId=k`, {})).status).toBe(200);
    const enc = await j("POST", `${base()}/ts-tamper/cryptoKeys/k:encrypt`, {
      plaintext: Buffer.from("x").toString("base64"),
    });
    const raw = Buffer.from(enc.body.ciphertext, "base64");
    raw[raw.length - 1] ^= 0xff;
    const dec = await j("POST", `${base()}/ts-tamper/cryptoKeys/k:decrypt`, {
      ciphertext: raw.toString("base64"),
    });
    expect(dec.status).not.toBe(200);
  });
});

describe("kms (SDK)", () => {
  it("creates a MAC key ring, crypto key, and version", async () => {
    const { key, version } = await createMacVersion("ts-sdk-create-ring", "ts-sdk-create-mac");

    expect(key.purpose).toBe("MAC");
    expect(version.algorithm).toBe("HMAC_SHA256");
  });

  it("macSign returns a 32-byte mac", async () => {
    const { client, version } = await createMacVersion("ts-sdk-sign-ring", "ts-sdk-sign-mac");

    const [sign] = await client.macSign({
      name: version.name,
      data: Buffer.from("mac payload ts"),
    });

    expect(sign.mac).toBeTruthy();
    const mac = Buffer.from(sign.mac as Uint8Array);
    expect(mac.length).toBe(32);
  });

  it("macVerify succeeds on the same data and mac", async () => {
    const { client, version } = await createMacVersion("ts-sdk-verify-ring", "ts-sdk-verify-mac");

    const data = Buffer.from("mac payload ts");
    const [sign] = await client.macSign({ name: version.name, data });
    const [verify] = await client.macVerify({
      name: version.name,
      data,
      mac: Buffer.from(sign.mac as Uint8Array),
    });

    expect(verify.success).toBe(true);
  });

  it("macVerify reports success=false on a tampered mac", async () => {
    const { client, version } = await createMacVersion("ts-sdk-tamper-ring", "ts-sdk-tamper-mac");

    const data = Buffer.from("mac payload ts");
    const [sign] = await client.macSign({ name: version.name, data });
    const tampered = Buffer.from(sign.mac as Uint8Array);
    tampered[0] ^= 0xff;

    const [verify] = await client.macVerify({
      name: version.name,
      data,
      mac: tampered,
    });

    expect(verify.success).toBe(false);
  });

  it("macSign rejects with a 400 on invalid base64 data", async () => {
    // The SDK never sends invalid base64 data: protobuf-js base64-decodes
    // string bytes client-side and throws "invalid encoding" before any
    // request goes out. The invalid-base64 check on the wire is only
    // reachable with a raw REST call, so this test posts straight at the
    // macSign endpoint (same style as the REST tests above).
    const ringId = "ts-sdk-bad-ring";
    const keyId = "ts-sdk-bad-mac";
    const res = await j("POST", `${base()}?keyRingId=${ringId}`);
    expect(res.status).toBe(200);
    const keyRes = await j("POST", `${base()}/${ringId}/cryptoKeys?cryptoKeyId=${keyId}`, { purpose: "MAC" });
    expect(keyRes.status).toBe(200);
    const verRes = await j("POST", `${base()}/${ringId}/cryptoKeys/${keyId}/cryptoKeyVersions`, { algorithm: "HMAC_SHA256" });
    expect(verRes.status).toBe(200);

    const bad = await j("POST", `${base()}/${ringId}/cryptoKeys/${keyId}/cryptoKeyVersions/1:macSign`, {
      data: "not-valid-base64!!!",
    });
    expect(bad.status).toBe(400);
    expect(bad.body.error.message).toContain("base64");
  });
});

describe("kms SDK (crypto key versions)", () => {
  const ring = `projects/${PROJECT}/locations/us-central1/keyRings/ts-sdk-versions`;

  it("creates versions for EC and RSA keys and lists them", async () => {
    const client = newKmsClient();
    await client.createKeyRing({ parent: SDK_PARENT, keyRingId: "ts-sdk-versions" });
    await client.createCryptoKey({
      parent: ring,
      cryptoKeyId: "ts-sdk-ec",
      cryptoKey: { purpose: "ASYMMETRIC_SIGN" },
    });
    const [version] = await client.createCryptoKeyVersion({
      parent: `${ring}/cryptoKeys/ts-sdk-ec`,
      cryptoKeyVersion: { algorithm: "EC_SIGN_P256_SHA256" },
    });
    expect(version.state).toBe("ENABLED");
    expect(version.algorithm).toBe("EC_SIGN_P256_SHA256");

    await client.createCryptoKey({
      parent: ring,
      cryptoKeyId: "ts-sdk-rsa",
      cryptoKey: { purpose: "ASYMMETRIC_DECRYPT" },
    });
    await client.createCryptoKeyVersion({
      parent: `${ring}/cryptoKeys/ts-sdk-rsa`,
      cryptoKeyVersion: { algorithm: "RSA_DECRYPT_OAEP_4096_SHA256" },
    });

    const [versions] = await client.listCryptoKeyVersions({
      parent: `${ring}/cryptoKeys/ts-sdk-ec`,
    });
    expect(versions.length).toBeGreaterThanOrEqual(1);
    expect(versions.map((v) => v.algorithm)).toContain("EC_SIGN_P256_SHA256");
  }, 30000);

  it("signs with an EC version and verifies against the public key", async () => {
    const client = newKmsClient();
    const name = `${ring}/cryptoKeys/ts-sdk-ec/cryptoKeyVersions/1`;
    const [sign] = await client.asymmetricSign({
      name,
      data: Buffer.from("ts sdk signature payload").toString("base64"),
    });
    expect(sign.signature).toBeTruthy();

    const [pk] = await client.getPublicKey({ name });
    expect(pk.pem).toContain("BEGIN PUBLIC KEY");

    const ok = verify(
      "sha256",
      Buffer.from("ts sdk signature payload"),
      createPublicKey(pk.pem!),
      Buffer.from(sign.signature as Uint8Array),
    );
    expect(ok).toBe(true);
  });

  it("decrypts OAEP ciphertext encrypted with the public key", async () => {
    const client = newKmsClient();
    const name = `${ring}/cryptoKeys/ts-sdk-rsa/cryptoKeyVersions/1`;
    const [pk] = await client.getPublicKey({ name });
    const ciphertext = publicEncrypt(
      { key: pk.pem!, padding: constants.RSA_PKCS1_OAEP_PADDING, oaepHash: "sha256" },
      Buffer.from("ts sdk decrypt payload"),
    );
    const [dec] = await client.asymmetricDecrypt({
      name,
      ciphertext: ciphertext.toString("base64"),
    });
    expect(Buffer.from(dec.plaintext as Uint8Array).toString()).toBe("ts sdk decrypt payload");
  });

  it("disables and destroys a version with visible state changes", async () => {
    const client = newKmsClient();
    const [key] = await client.createCryptoKey({
      parent: ring,
      cryptoKeyId: "ts-sdk-state",
      cryptoKey: { purpose: "MAC" },
    });
    const [version] = await client.createCryptoKeyVersion({
      parent: key.name!,
      cryptoKeyVersion: { algorithm: "HMAC_SHA256" },
    });
    const name = version.name!;

    const [disabled] = await client.updateCryptoKeyVersion({
      cryptoKeyVersion: { name, state: "DISABLED" },
      updateMask: { paths: ["state"] },
    });
    expect(disabled.state).toBe("DISABLED");

    const [destroyed] = await client.destroyCryptoKeyVersion({ name });
    expect(destroyed.state).toBe("DESTROY_SCHEDULED");
  });
});
