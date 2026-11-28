import { ApiError, Storage } from "@google-cloud/storage";
import { beforeAll, describe, expect, it } from "vitest";

function newClient(): Storage {
  const host = process.env.GCP_LOCAL_HOST;
  if (!host) throw new Error("GCP_LOCAL_HOST not set");
  process.env.STORAGE_EMULATOR_HOST = `http://${host}`;
  return new Storage({
    projectId: "local-project",
    apiEndpoint: `http://${host}`,
  });
}

describe("storage", () => {
  let storage: Storage;

  beforeAll(() => {
    storage = newClient();
  });

  it("creates a bucket, uploads, downloads, lists and deletes", async () => {
    const [bucket] = await storage.createBucket("ts-bucket");
    const file = bucket.file("greeting.txt");
    await file.save("hello from typescript", { contentType: "text/plain" });

    const [data] = await file.download();
    expect(data.toString()).toBe("hello from typescript");

    const [files] = await bucket.getFiles();
    expect(files.map((f) => f.name)).toEqual(["greeting.txt"]);

    await file.delete();
    await bucket.delete();
  });

  it("returns 404 for a missing object", async () => {
    const [bucket] = await storage.createBucket("ts-bucket-2");
    try {
      await expect(bucket.file("nope").download()).rejects.toMatchObject({
        code: 404,
      });
      let err: ApiError | undefined;
      try {
        await bucket.file("nope").getMetadata();
      } catch (caught) {
        err = caught as ApiError;
      }
      expect(err?.errors).toEqual([
        { message: "object not found", domain: "global", reason: "notFound" },
      ]);
      expect(err?.errors?.[0].message).toBe(err?.message);
    } finally {
      await bucket.delete();
    }
  });

  it("returns 409 for a duplicate bucket create", async () => {
    const [bucket] = await storage.createBucket("ts-bucket-duplicate");
    try {
      let err: ApiError | undefined;
      try {
        await storage.createBucket("ts-bucket-duplicate");
      } catch (caught) {
        err = caught as ApiError;
      }
      expect(err?.code).toBe(409);
      expect(err?.errors).toEqual([
        {
          message: "bucket already exists",
          domain: "global",
          reason: "duplicate",
        },
      ]);
      expect(err?.errors?.[0].message).toBe(err?.message);
    } finally {
      await bucket.delete();
    }
  });
});
