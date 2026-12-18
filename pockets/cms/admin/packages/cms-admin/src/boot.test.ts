import { test } from "node:test";
import assert from "node:assert/strict";
import { classifyFailure, contractNotice, defaultPreviewBase, loginHref } from "./boot.ts";

const origin = "https://cms.example";

// Shaped like @gopernicus/cms-client's CmsApiError, which boot.ts reads
// structurally (the tests run before the client is built).
class CmsApiError extends Error {
  override readonly name = "CmsApiError";
  readonly status: number;
  constructor(status: number, body: { message: string }) {
    super(body.message);
    this.status = status;
  }
}

test("loginHref sets return_to and keeps the login URL's own query", () => {
  assert.equal(loginHref("/login", "/studio/page/1?x=1", origin), "/login?return_to=%2Fstudio%2Fpage%2F1%3Fx%3D1");
  assert.equal(loginHref("/auth/login?flow=admin", "/studio/", origin), "/auth/login?flow=admin&return_to=%2Fstudio%2F");
  assert.equal(loginHref("https://id.example/login", "/studio/", origin), "https://id.example/login?return_to=%2Fstudio%2F");
});

test("a 401 signs in, a 403 is denied and never a login, anything else is an error", () => {
  assert.deepEqual(classifyFailure(new CmsApiError(401, { message: "unauthorized" })), { kind: "signedOut" });
  assert.deepEqual(classifyFailure(new CmsApiError(403, { message: "forbidden" })), { kind: "denied", message: "forbidden" });
  assert.deepEqual(classifyFailure(new CmsApiError(500, { message: "boom" })), { kind: "error", message: "boom" });
  assert.deepEqual(classifyFailure(new TypeError("Failed to fetch")), { kind: "error", message: "Failed to fetch" });
  assert.deepEqual(classifyFailure("??"), { kind: "error", message: "The admin could not load." });
});

test("contract fits map to nothing, a warning or a block", () => {
  assert.deepEqual(contractNotice("match", "0.3", "0.3"), { kind: "none" });
  assert.deepEqual(contractNotice("minor", "1.3", "1.2"), { kind: "warn", server: "1.3", client: "1.2" });
  assert.deepEqual(contractNotice("major", "0.4", "0.3"), { kind: "block", server: "0.4", client: "0.3" });
});

test("the preview sits beside the admin API by default", () => {
  assert.equal(defaultPreviewBase("/admin/api"), "/admin/preview");
  assert.equal(defaultPreviewBase("/studio/api/"), "/studio/preview");
  assert.equal(defaultPreviewBase("/elsewhere"), "/elsewhere/preview");
});
