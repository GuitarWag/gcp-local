import { constants, createPublicKey, generateKeyPairSync, publicEncrypt, verify } from "node:crypto";
import { writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { beforeAll, describe, expect, it } from "vitest";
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

describe("kms", () => {
  const base = () => `http://${host()}/v1/projects/${PROJECT}/locations/us/keyRings`;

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
    expect((await j("POST", `${base()}/ts-tamper/cryptoKeys?cryptoKeyId=k`, { purpose: "ENCRYPT_DECRYPT" })).status).toBe(200);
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

function newKmsClient(): KeyManagementServiceClient {
  // The SDK needs a service account key it can parse; the emulator's own
  // fake-creds file carries an unparseable key, so write a throwaway one.
  const { privateKey } = generateKeyPairSync("rsa", { modulusLength: 2048 });
  const credsPath = join(tmpdir(), "gcp-local-ts-kms-creds.json");
  writeFileSync(
    credsPath,
    JSON.stringify({
      type: "service_account",
      project_id: PROJECT,
      private_key_id: "ts-test-key-id",
      private_key: privateKey.export({ type: "pkcs8", format: "pem" }).toString(),
      client_email: `gcp-local@${PROJECT}.iam.gserviceaccount.com`,
      client_id: "100000000000000000000",
      auth_uri: "https://localhost/authorize",
      token_uri: "https://localhost/token",
      auth_provider_x509_cert_url: "https://www.googleapis.com/oauth2/v1/certs",
      client_x509_cert_url: "https://localhost/cert.pem",
    }),
  );
  process.env.GOOGLE_APPLICATION_CREDENTIALS = credsPath;
  const h = host();
  return new KeyManagementServiceClient({
    servicePath: h.split(":")[0],
    port: Number(h.split(":")[1]),
    protocol: "http",
    fallback: "rest",
    projectId: PROJECT,
  });
}

describe("kms SDK (crypto key versions)", () => {
  let client: KeyManagementServiceClient;
  const ring = "projects/local-project/locations/us/keyRings/ts-sdk-versions";

  beforeAll(async () => {
    client = newKmsClient();
    await client.createKeyRing({
      parent: `projects/${PROJECT}/locations/us`,
      keyRingId: "ts-sdk-versions",
    });
  });

  it("creates versions for EC, RSA and HMAC keys and lists them", async () => {
    await client.createCryptoKey({
      parent: ring,
      cryptoKeyId: "ts-sdk-ec",
      cryptoKey: {
        purpose: "ASYMMETRIC_SIGN",
        versionTemplate: { algorithm: "EC_SIGN_P256_SHA256" },
      },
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
      cryptoKey: {
        purpose: "ASYMMETRIC_DECRYPT",
        versionTemplate: { algorithm: "RSA_DECRYPT_OAEP_4096_SHA256" },
      },
    });
    await client.createCryptoKeyVersion({
      parent: `${ring}/cryptoKeys/ts-sdk-rsa`,
      cryptoKeyVersion: { algorithm: "RSA_DECRYPT_OAEP_4096_SHA256" },
    });

    await client.createCryptoKey({
      parent: ring,
      cryptoKeyId: "ts-sdk-hmac",
      cryptoKey: {
        purpose: "MAC",
        versionTemplate: { algorithm: "HMAC_SHA256" },
      },
    });
    await client.createCryptoKeyVersion({
      parent: `${ring}/cryptoKeys/ts-sdk-hmac`,
      cryptoKeyVersion: { algorithm: "HMAC_SHA256" },
    });

    const [versions] = await client.listCryptoKeyVersions({
      parent: `${ring}/cryptoKeys/ts-sdk-ec`,
    });
    expect(versions.length).toBeGreaterThanOrEqual(1);
    expect(versions.map((v) => v.algorithm)).toContain("EC_SIGN_P256_SHA256");
  }, 30000);

  it("signs with an EC version and verifies against the public key", async () => {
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
      Buffer.from(sign.signature!, "base64"),
    );
    expect(ok).toBe(true);
  });

  it("decrypts OAEP ciphertext encrypted with the public key", async () => {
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
    expect(Buffer.from(dec.plaintext!, "base64").toString()).toBe("ts sdk decrypt payload");
  });

  it("signs and verifies a MAC, and rejects a wrong tag", async () => {
    const name = `${ring}/cryptoKeys/ts-sdk-hmac/cryptoKeyVersions/1`;
    const data = Buffer.from("ts sdk mac payload").toString("base64");
    const [signed] = await client.macSign({ name, data });
    expect(signed.mac).toBeTruthy();

    const [ok] = await client.macVerify({ name, data, mac: signed.mac });
    expect(ok.success).toBe(true);

    const [bad] = await client.macVerify({
      name,
      data,
      mac: Buffer.from("wrong tag").toString("base64"),
    });
    expect(bad.success).toBe(false);
  });

  it("disables and destroys a version with visible state changes", async () => {
    const [version] = await client.createCryptoKeyVersion({
      parent: `${ring}/cryptoKeys/ts-sdk-hmac`,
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
