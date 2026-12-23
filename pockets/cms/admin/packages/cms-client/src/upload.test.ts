import { test } from "node:test";
import assert from "node:assert/strict";
import { formatBytes, uploadRefusal } from "./upload.ts";

const caps = { upload: { max_bytes: 32 << 20, allowed_types: ["image/png", "image/jpeg", "application/pdf"] } };

test("uploadRefusal passes a listed type within the cap", () => {
  assert.equal(uploadRefusal({ size: 1024, type: "image/png" }, caps), null);
  assert.equal(uploadRefusal({ size: 32 << 20, type: "IMAGE/JPEG" }, caps), null, "at the cap, any case");
  assert.equal(uploadRefusal({ size: 10, type: "application/pdf; charset=binary" }, caps), null);
});

test("uploadRefusal refuses an empty file, an oversized one, and an unlisted known type", () => {
  assert.equal(uploadRefusal({ size: 0, type: "image/png" }, caps), "The file is empty.");
  assert.equal(uploadRefusal({ size: (32 << 20) + 1, type: "image/png" }, caps), "The file is larger than the 32 MB upload limit.");
  assert.equal(uploadRefusal({ size: 40 << 20, type: "" }, caps), "The file is larger than the 32 MB upload limit.", "size before type");
  assert.equal(uploadRefusal({ size: 10, type: "text/html" }, caps), "Files of type text/html can't be uploaded. Allowed: image/png, image/jpeg, application/pdf.");
});

test("uploadRefusal leaves an unknown type, an empty allow-list and a missing policy to the server", () => {
  assert.equal(uploadRefusal({ size: 10, type: "" }, caps), null);
  assert.equal(uploadRefusal({ size: 10, type: "text/html" }, { upload: { max_bytes: 100, allowed_types: [] } }), null);
  assert.equal(uploadRefusal({ size: 1 << 30, type: "text/html" }, undefined), null);
  assert.equal(uploadRefusal({ size: 0, type: "" }, undefined), "The file is empty.");
  assert.equal(uploadRefusal({ size: 200, type: "image/png" }, { upload: { max_bytes: 0, allowed_types: [] } }), null, "no cap");
});

test("formatBytes", () => {
  assert.equal(formatBytes(1), "1 byte");
  assert.equal(formatBytes(512), "512 bytes");
  assert.equal(formatBytes(1024), "1 KB");
  assert.equal(formatBytes(1536), "1.5 KB");
  assert.equal(formatBytes(12_900_000), "12.3 MB");
  assert.equal(formatBytes(32 << 20), "32 MB");
  assert.equal(formatBytes(3 * 1024 ** 3), "3 GB");
});
