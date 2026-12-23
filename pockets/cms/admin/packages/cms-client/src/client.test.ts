import { test } from "node:test";
import assert from "node:assert/strict";
import { createClient } from "./client.ts";
import { CmsApiError } from "./errors.ts";

interface Seen {
  url: string;
  method: string;
  headers: Record<string, string>;
  body: BodyInit | null | undefined;
  credentials: RequestCredentials | undefined;
}

// fakeFetch records each request and answers with the next queued response.
function fakeFetch(...responses: Response[]) {
  const seen: Seen[] = [];
  const fetch = async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    seen.push({
      url: String(input),
      method: init?.method ?? "GET",
      headers: (init?.headers ?? {}) as Record<string, string>,
      body: init?.body,
      credentials: init?.credentials,
    });
    const next = responses.shift();
    if (next === undefined) throw new Error("unexpected request " + String(input));
    return next;
  };
  return { fetch: fetch as typeof globalThis.fetch, seen };
}

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

test("requests carry the base URL, method, JSON body and same-origin credentials", async () => {
  const { fetch, seen } = fakeFetch(json(201, { id: "e1" }), json(200, { id: "e1" }), new Response(null, { status: 204 }));
  const c = createClient({ baseUrl: "/studio/api/", fetch });

  await c.entries.create({ type: "article", title: "Hello" });
  await c.entries.publish("e1");
  assert.equal(await c.entries.remove("e/1"), undefined);

  assert.deepEqual(
    seen.map((s) => [s.method, s.url]),
    [
      ["POST", "/studio/api/entries"],
      ["POST", "/studio/api/entries/e1/publish"],
      ["DELETE", "/studio/api/entries/e%2F1"],
    ],
  );
  assert.equal(seen[0]?.headers["Content-Type"], "application/json");
  assert.equal(seen[0]?.body, JSON.stringify({ type: "article", title: "Hello" }));
  // The server's guard refuses a write without a JSON content type, bodiless or not.
  assert.equal(seen[1]?.headers["Content-Type"], "application/json");
  assert.equal(seen[1]?.body, undefined);
  assert.equal(seen[2]?.headers["Content-Type"], "application/json");
  assert.ok(seen.every((s) => s.credentials === "same-origin"));
});

test("reads send no content type", async () => {
  const { fetch, seen } = fakeFetch(json(200, { contract: "0.1", types: [], blocks: [], kinds: [] }));
  await createClient({ fetch }).schema();
  assert.equal(seen[0]?.method, "GET");
  assert.equal(seen[0]?.headers["Content-Type"], undefined);
});

test("entries.list encodes only the parameters given", async () => {
  const { fetch, seen } = fakeFetch(json(200, { items: [] }), json(200, { items: [] }));
  const c = createClient({ fetch });

  await c.entries.list({ type: "article" });
  await c.entries.list({ type: "page", status: "draft", q: "50% off", cursor: "abc", limit: 20 });

  assert.equal(seen[0]?.url, "/admin/api/entries?type=article");
  assert.equal(seen[1]?.url, "/admin/api/entries?type=page&status=draft&q=50%25+off&cursor=abc&limit=20");
});

test("a JSON error body becomes a CmsApiError with its fields", async () => {
  const { fetch } = fakeFetch(
    json(400, { message: "title is required", code: "invalid", fields: [{ field: "title", message: "required" }] }),
  );
  const c = createClient({ fetch });

  await assert.rejects(c.entries.update("e1", { title: "" }), (e: unknown) => {
    assert.ok(e instanceof CmsApiError);
    assert.equal(e.status, 400);
    assert.equal(e.message, "title is required");
    assert.equal(e.code, "invalid");
    assert.deepEqual(e.fields, [{ field: "title", message: "required" }]);
    return true;
  });
});

test("a non-JSON error body keeps its text", async () => {
  const { fetch } = fakeFetch(new Response("upstream timed out\n", { status: 502 }));
  await assert.rejects(createClient({ fetch }).schema(), { name: "CmsApiError", status: 502, message: "upstream timed out" });
});

test("401 and 403 call onUnauthorized and still reject", async () => {
  const { fetch } = fakeFetch(json(401, { message: "unauthorized" }), json(403, { message: "forbidden" }), json(404, { message: "not found" }));
  const statuses: number[] = [];
  const c = createClient({ fetch, onUnauthorized: (e) => statuses.push(e.status) });

  await assert.rejects(c.schema(), { status: 401 });
  await assert.rejects(c.schema(), { status: 403 });
  await assert.rejects(c.entries.get("x"), { status: 404 });
  assert.deepEqual(statuses, [401, 403]);
});

test("drafts.get answers null on 404 and rejects otherwise", async () => {
  const { fetch, seen } = fakeFetch(json(404, { message: "not found" }), json(500, { message: "internal" }));
  const c = createClient({ fetch });

  assert.equal(await c.drafts.get("e1"), null);
  await assert.rejects(c.drafts.get("e1"), { status: 500 });
  assert.equal(seen[0]?.url, "/admin/api/entries/e1/draft");
});

test("media.upload sends one multipart file part and no JSON content type", async () => {
  const { fetch, seen } = fakeFetch(json(201, { id: "a1" }));
  const c = createClient({ fetch });

  await c.media.upload(new Blob(["png bytes"], { type: "image/png" }), "photo.png");

  const body = seen[0]?.body;
  assert.ok(body instanceof FormData);
  const file = body.get("file");
  assert.ok(file instanceof File);
  assert.equal(file.name, "photo.png");
  assert.equal(seen[0]?.headers["Content-Type"], undefined, "fetch sets the multipart boundary");
});

test("media.list sends only the query given and reads a page", async () => {
  const { fetch, seen } = fakeFetch(
    json(200, { items: [] }),
    json(200, { items: [{ id: "a1" }], next_cursor: "c2", has_more: true }),
  );
  const c = createClient({ fetch });
  await c.media.list();
  const page = await c.media.list({ q: "logo png", limit: 2, cursor: "c1" });
  assert.equal(seen[0]?.url, "/admin/api/media");
  assert.equal(seen[1]?.url, "/admin/api/media?q=logo+png&limit=2&cursor=c1");
  assert.equal(page.next_cursor, "c2");
  assert.equal(page.has_more, true);
});

test("checkContract compares the schema's contract with the client's", async () => {
  const { fetch } = fakeFetch(json(200, { contract: "0.9", types: [], blocks: [], kinds: [] }), json(200, { contract: "0.5", types: [], blocks: [], kinds: [] }));
  const c = createClient({ fetch });

  assert.deepEqual(await c.checkContract(), { server: "0.9", client: "0.9", fit: "match" });
  assert.equal((await c.checkContract()).fit, "major");
});

test("draft writes carry the token the editor holds, and a stale answer carries the stored one", async () => {
  const stale = { message: "stale write", code: "stale", current_updated_at: "2026-12-18T10:00:00.000002Z" };
  const { fetch, seen } = fakeFetch(
    json(200, { entry_id: "e1", updated_at: "2026-12-18T10:00:00.000001Z" }),
    json(200, { entry_id: "e1", updated_at: "2026-12-18T10:00:00.000002Z" }),
    json(409, stale),
    new Response(null, { status: 204 }),
    json(200, { id: "e1" }),
    json(200, { id: "e1" }),
  );
  const c = createClient({ fetch });

  await c.drafts.save("e1", { title: "A" });
  await c.drafts.save("e1", { title: "B" }, "2026-12-18T10:00:00.000001Z");
  const err = await c.entries.publish("e1", "2026-12-18T10:00:00.000001Z").catch((e: unknown) => e);
  assert.ok(err instanceof CmsApiError);
  assert.equal(err.status, 409);
  assert.equal(err.code, "stale");
  assert.equal(err.currentUpdatedAt, "2026-12-18T10:00:00.000002Z");
  await c.drafts.discard("e1", "2026-12-18T10:00:00.000002Z");
  await c.entries.publish("e1");
  await c.entries.publish("e1", "");

  assert.equal(seen[0]?.body, JSON.stringify({ title: "A" }), "no token: the editor saw no draft");
  assert.equal(seen[1]?.body, JSON.stringify({ title: "B", expected_updated_at: "2026-12-18T10:00:00.000001Z" }));
  assert.equal(seen[2]?.body, JSON.stringify({ expected_updated_at: "2026-12-18T10:00:00.000001Z" }));
  assert.deepEqual([seen[3]?.method, seen[3]?.body], ["DELETE", JSON.stringify({ expected_updated_at: "2026-12-18T10:00:00.000002Z" })]);
  assert.equal(seen[4]?.body, undefined);
  assert.equal(seen[5]?.body, undefined, "an empty token is no token");
});

test("a stale answer with no draft left has no current token", () => {
  const gone = new CmsApiError(409, { message: "stale write", code: "stale", current_updated_at: "0001-01-01T00:00:00Z" });
  assert.equal(gone.currentUpdatedAt, undefined);
  assert.equal(new CmsApiError(409, { message: "x", code: "stale", current_updated_at: "2026-12-18T10:00:00Z" }).currentUpdatedAt, "2026-12-18T10:00:00Z");
});
