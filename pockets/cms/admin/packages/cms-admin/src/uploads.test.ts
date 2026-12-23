import { test } from "node:test";
import assert from "node:assert/strict";
import type { Asset } from "@gopernicus/cms-client";
import { emptyQueue, nextUpload, uploadReducer, uploadsPending, type UploadQueue } from "./uploads.ts";

const file = (name: string, body = "x", type = "image/png") => new File([body], name, { type });
const asset = (id: string, filename: string): Asset => ({
  id, filename, content_type: "image/png", size: 1, alt: "", width: 3, height: 2, url: `/media/${id}/file`, created_at: "2026-12-23T10:00:00Z",
});
const noRefusal = () => null;
const states = (q: UploadQueue) => q.rows.map((r) => `${r.file.name}:${r.state}`);

test("files upload one at a time, in the order chosen", () => {
  let q = uploadReducer(emptyQueue, { type: "add", files: [file("a.png"), file("b.png")], refusal: noRefusal });
  assert.deepEqual(states(q), ["a.png:waiting", "b.png:waiting"]);
  assert.equal(uploadsPending(q), true);
  const first = nextUpload(q)!;
  assert.equal(first.file.name, "a.png");
  q = uploadReducer(q, { type: "start", key: first.key });
  assert.equal(nextUpload(q), undefined, "one at a time");
  q = uploadReducer(q, { type: "done", key: first.key, asset: asset("a1", "a.png") });
  assert.equal(nextUpload(q)?.file.name, "b.png");
  q = uploadReducer(q, { type: "start", key: nextUpload(q)!.key });
  q = uploadReducer(q, { type: "done", key: q.rows[1]!.key, asset: asset("a2", "b.png") });
  assert.deepEqual(states(q), ["a.png:done", "b.png:done"]);
  assert.equal(uploadsPending(q), false);
  assert.equal(nextUpload(q), undefined);
});

test("a refused file fails at once, without Retry, and the rest still upload", () => {
  const q = uploadReducer(emptyQueue, { type: "add", files: [file("big.png"), file("ok.png")], refusal: (f) => (f.name === "big.png" ? "too big" : null) });
  assert.deepEqual(states(q), ["big.png:failed", "ok.png:waiting"]);
  assert.deepEqual(q.rows[0]!.failure, { message: "too big", signedOut: false, retry: false });
  assert.equal(nextUpload(q)?.file.name, "ok.png");
  assert.deepEqual(states(uploadReducer(q, { type: "retry", key: q.rows[0]!.key })), ["big.png:failed", "ok.png:waiting"], "no Retry for a refusal");
});

test("a 401 stops the queue and keeps the rows; Retry resumes it", () => {
  let q = uploadReducer(emptyQueue, { type: "add", files: [file("a.png"), file("b.png")], refusal: noRefusal });
  const a = q.rows[0]!.key;
  q = uploadReducer(q, { type: "start", key: a });
  q = uploadReducer(q, { type: "fail", key: a, failure: { message: "session ended", signedOut: true, retry: true } });
  assert.equal(q.stopped, true);
  assert.deepEqual(states(q), ["a.png:failed", "b.png:waiting"]);
  assert.equal(nextUpload(q), undefined, "stopped");
  assert.equal(uploadsPending(q), true, "b still waits");
  q = uploadReducer(q, { type: "retry", key: a });
  assert.equal(q.stopped, false);
  assert.equal(nextUpload(q)?.file.name, "a.png", "the retried row goes first, in its place");
});

test("another failure keeps the queue running", () => {
  let q = uploadReducer(emptyQueue, { type: "add", files: [file("a.png"), file("b.png")], refusal: noRefusal });
  q = uploadReducer(q, { type: "start", key: q.rows[0]!.key });
  q = uploadReducer(q, { type: "fail", key: q.rows[0]!.key, failure: { message: "unsupported file type", signedOut: false, retry: true } });
  assert.equal(q.stopped, false);
  assert.equal(nextUpload(q)?.file.name, "b.png");
});

test("cancel removes a waiting row only", () => {
  let q = uploadReducer(emptyQueue, { type: "add", files: [file("a.png"), file("b.png")], refusal: noRefusal });
  q = uploadReducer(q, { type: "start", key: q.rows[0]!.key });
  q = uploadReducer(q, { type: "cancel", key: q.rows[0]!.key });
  q = uploadReducer(q, { type: "cancel", key: q.rows[1]!.key });
  assert.deepEqual(states(q), ["a.png:uploading"]);
});

test("row keys stay unique across adds, and a done row follows its asset", () => {
  let q = uploadReducer(emptyQueue, { type: "add", files: [file("a.png")], refusal: noRefusal });
  q = uploadReducer(q, { type: "add", files: [file("a.png")], refusal: noRefusal });
  assert.notEqual(q.rows[0]!.key, q.rows[1]!.key);
  q = uploadReducer(q, { type: "start", key: q.rows[0]!.key });
  q = uploadReducer(q, { type: "done", key: q.rows[0]!.key, asset: asset("a1", "a.png") });
  q = uploadReducer(q, { type: "asset", id: "a1", asset: { ...asset("a1", "a.png"), alt: "A red square" } });
  assert.equal(q.rows[0]!.asset?.alt, "A red square");
  q = uploadReducer(q, { type: "asset", id: "a1", asset: null });
  assert.deepEqual(states(q), ["a.png:waiting"]);
});
