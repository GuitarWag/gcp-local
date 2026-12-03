import { describe, expect, it, beforeAll, afterAll } from "vitest";
import { google } from "googleapis";
import type { iam_v1 } from "googleapis";
import { IAMCredentialsClient } from "@google-cloud/iam-credentials";

const PROJECT = "local-project";

// Same rootUrl override pattern as monitoring.test.ts: googleapis builds
// every URL from the version-level rootUrl, so one assignment redirects the
// whole client at the emulator.
function host(): string {
  const h = process.env.GCP_LOCAL_HOST;
  if (!h) throw new Error("GCP_LOCAL_HOST not set");
  return h;
}

let iam: iam_v1.Iam;

beforeAll(() => {
  iam = google.iam("v1") as iam_v1.Iam;
  iam.context._options.rootUrl = `http://${host()}/`;
});

afterAll(() => {
  delete iam.context._options.rootUrl;
});

function uniqueRoleId(prefix: string): string {
  return `${prefix}_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 8)}`;
}

describe("projects.roles REST client", () => {
  it("create/get/list/patch/delete/undelete a custom role", async () => {
    const roleId = uniqueRoleId("ts_role");
    const name = `projects/${PROJECT}/roles/${roleId}`;

    const created = await iam.projects.roles.create({
      parent: `projects/${PROJECT}`,
      requestBody: {
        roleId,
        role: {
          title: "TS Role",
          description: "created by the TS test",
          stage: "BETA",
          includedPermissions: ["storage.objects.get", "storage.buckets.get"],
        },
      },
    });
    expect(created.status).toBe(200);
    expect(created.data?.name).toBe(name);
    expect(created.data?.title).toBe("TS Role");
    expect(created.data?.stage).toBe("BETA");
    expect(created.data?.deleted).not.toBe(true);
    expect(created.data?.includedPermissions).toEqual(["storage.objects.get", "storage.buckets.get"]);
    const etag = created.data?.etag;
    expect(etag).toBeTruthy();

    const fetched = await iam.projects.roles.get({ name });
    expect(fetched.data?.name).toBe(name);
    expect(fetched.data?.title).toBe("TS Role");

    const list = await iam.projects.roles.list({
      parent: `projects/${PROJECT}`,
      view: "FULL",
    });
    const ids = (list.data?.roles ?? []).map((r) => r.name);
    expect(ids).toContain(name);
    const full = list.data?.roles?.find((r) => r.name === name);
    expect(full?.includedPermissions).toEqual(["storage.objects.get", "storage.buckets.get"]);

    const basic = await iam.projects.roles.list({
      parent: `projects/${PROJECT}`,
      view: "BASIC",
    });
    const basicEntry = basic.data?.roles?.find((r) => r.name === name);
    expect(basicEntry).toBeTruthy();
    expect(basicEntry?.includedPermissions).toBeUndefined();

    const patched = await iam.projects.roles.patch({
      name,
      updateMask: "title",
      requestBody: { title: "TS Role Updated" },
    });
    expect(patched.data?.title).toBe("TS Role Updated");
    expect(patched.data?.etag).not.toBe(etag);

    const afterDelete = await iam.projects.roles.delete({
      name,
      etag: patched.data?.etag ?? undefined,
    });
    expect(afterDelete.data?.deleted).toBe(true);

    const hidden = await iam.projects.roles.list({ parent: `projects/${PROJECT}` });
    expect((hidden.data?.roles ?? []).map((r) => r.name)).not.toContain(name);

    const withDeleted = await iam.projects.roles.list({
      parent: `projects/${PROJECT}`,
      showDeleted: true,
    });
    expect((withDeleted.data?.roles ?? []).map((r) => r.name)).toContain(name);

    const undeleted = await iam.projects.roles.undelete({ name });
    expect(undeleted.data?.deleted).toBeFalsy();

    const finalGet = await iam.projects.roles.get({ name });
    expect(finalGet.data?.title).toBe("TS Role Updated");
  });

  it("rejects a duplicate roleId with 409 ALREADY_EXISTS", async () => {
    const roleId = uniqueRoleId("ts_dup");
    await iam.projects.roles.create({
      parent: `projects/${PROJECT}`,
      requestBody: { roleId, role: { title: "first" } },
    });

    const err = await iam.projects.roles
      .create({
        parent: `projects/${PROJECT}`,
        requestBody: { roleId, role: { title: "second" } },
      })
      .then(
        () => undefined,
        (e: unknown) => e,
      );
    expect(err).toBeDefined();
    const got = err as { code?: number };
    expect(got.code).toBe(409);
  });

  it("creates a mixed-case roleId and reads it back", async () => {
    const roleId = `myCustomRole_${Date.now().toString(36)}`;
    const name = `projects/${PROJECT}/roles/${roleId}`;

    const created = await iam.projects.roles.create({
      parent: `projects/${PROJECT}`,
      requestBody: { roleId, role: { title: "Mixed Case" } },
    });
    expect(created.status).toBe(200);
    expect(created.data?.name).toBe(name);

    const fetched = await iam.projects.roles.get({ name });
    expect(fetched.data?.title).toBe("Mixed Case");
  });

  it("rejects an invalid roleId with 400 INVALID_ARGUMENT", async () => {
    for (const roleId of ["Bad Id!", "bad-id", "ab"]) {
      const err = await iam.projects.roles
        .create({
          parent: `projects/${PROJECT}`,
          requestBody: { roleId, role: { title: "nope" } },
        })
        .then(
          () => undefined,
          (e: unknown) => e,
        );
      expect(err).toBeDefined();
      const got = err as { code?: number };
      expect(got.code).toBe(400);
    }
  });

  it("returns 404 for an unknown custom role", async () => {
    const err = await iam.projects.roles
      .get({ name: `projects/${PROJECT}/roles/${uniqueRoleId("ts_missing")}` })
      .then(
        () => undefined,
        (e: unknown) => e,
      );
    expect(err).toBeDefined();
    const got = err as { code?: number };
    expect(got.code).toBe(404);
  });
});

describe("predefined roles REST client", () => {
  it("roles.get returns owner, roles.list contains it, unknown is 404", async () => {
    const owner = await iam.roles.get({ name: "roles/owner" });
    expect(owner.data?.name).toBe("roles/owner");
    expect(owner.data?.title).toBeTruthy();

    const list = await iam.roles.list({ view: "FULL" });
    const names = (list.data?.roles ?? []).map((r) => r.name);
    expect(names).toContain("roles/owner");

    const unknown = await iam.roles.get({ name: "roles/does_not_exist" }).then(
      () => undefined,
      (e: unknown) => e,
    );
    expect(unknown).toBeDefined();
    expect((unknown as { code?: number }).code).toBe(404);
  });

  it("roles.list BASIC omits includedPermissions", async () => {
    const list = await iam.roles.list({ view: "BASIC" });
    for (const r of (list.data?.roles ?? [])) {
      expect(r.includedPermissions).toBeUndefined();
    }
  });

  it("queryGrantableRoles returns the catalog for a project", async () => {
    const res = await iam.roles.queryGrantableRoles({
      requestBody: {
        fullResourceName: `//cloudresourcemanager.googleapis.com/projects/${PROJECT}`,
        view: "FULL",
      },
    });
    const names = (res.data?.roles ?? []).map((r) => r.name);
    expect(names).toContain("roles/owner");
    expect(names).toContain("roles/viewer");
  });

  it("queryGrantableRoles rejects a missing fullResourceName with 400", async () => {
    const err = await iam.roles
      .queryGrantableRoles({ requestBody: {} })
      .then(
        () => undefined,
        (e: unknown) => e,
      );
    expect(err).toBeDefined();
    expect((err as { code?: number }).code).toBe(400);
  });
});

// --- iamcredentials: disabled account refuses signJwt until re-enabled ---

const SERVICE_ACCOUNT = "ts-sign-jwt-disabled@local-project.iam.gserviceaccount.com";

function newClient() {
  const h = host();
  const port = Number(h.split(":").pop());
  const anonAuth = {
    async fetch(url: string, init?: Record<string, unknown>) {
      const { responseType: _rt, validateStatus: _vs, agent: _agent, ...rest } = init ?? {};
      return fetch(url, rest as RequestInit);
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
  return c;
}

function signedJwtPayload(): string {
  return JSON.stringify({ sub: "user@example.com", iat: 313435 });
}

describe("iamcredentials: disabled service account", () => {
  it("refuses signJwt (404) on a disabled account, then serves it after :enable", async () => {
    const created = await iam.projects.serviceAccounts.create({
      name: `projects/${PROJECT}`,
      requestBody: {
        accountId: "ts-sign-jwt-disabled",
        serviceAccount: { displayName: "TS Disabled Sign Jwt" },
      },
    });
    const email = created.data?.email;
    expect(email).toBe(SERVICE_ACCOUNT);

    const accountName = `projects/${PROJECT}/serviceAccounts/${SERVICE_ACCOUNT}`;

    await iam.projects.serviceAccounts.disable({ name: accountName });

    const client = newClient();
    const disabled = await client
      .signJwt({
        name: `projects/-/serviceAccounts/${SERVICE_ACCOUNT}`,
        payload: signedJwtPayload(),
      })
      .then(
        () => undefined,
        (e: unknown) => e,
      );
    expect(disabled).toBeDefined();
    const disabledErr = disabled as { code?: number; httpStatusCode?: number; message?: string };
    expect(disabledErr.code).toBe(5);
    expect(disabledErr.httpStatusCode).toBe(404);

    await iam.projects.serviceAccounts.enable({ name: accountName });

    const enabledClient = newClient();
    const [response] = await enabledClient.signJwt({
      name: `projects/-/serviceAccounts/${SERVICE_ACCOUNT}`,
      payload: signedJwtPayload(),
    });
    expect(response?.keyId).toBeTruthy();
    expect(response?.signedJwt?.split(".")).toHaveLength(3);
  });
});
