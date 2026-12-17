import { test } from "node:test";
import assert from "node:assert/strict";
import type { Draft, Entry } from "@gopernicus/cms-client";
import { clearFieldErrors, formFromEntry, inputFromForm, renderedSpine, routeErrors, sameForm, sentence } from "./entryForm.ts";

const entry: Entry = {
  id: "e1", type: "page", slug: "about", title: "About", status: "published", excerpt: "", author: "ann",
  template: "default", parent_id: "", menu_order: 0, body: null, fields: { tagline: "hi" }, term_ids: ["t2", "t1"],
  published_at: null, created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z", has_draft: true,
};
const draft: Draft = {
  entry_id: "e1", title: "About us", slug: "", excerpt: "x", author: "ann", template: "default", parent_id: "p1",
  menu_order: 2, body: { type: "doc", content: [] }, fields: {}, term_ids: [], updated_at: "2026-12-02T00:00:00Z",
};

test("the form comes from the draft when there is one, the entry otherwise", () => {
  const live = formFromEntry(entry, null);
  assert.equal(live.title, "About");
  assert.equal(live.body, undefined);
  assert.deepEqual(live.fields, { tagline: "hi" });
  const wc = formFromEntry(entry, draft);
  assert.equal(wc.title, "About us");
  assert.equal(wc.slug, "about", "an empty draft slug keeps the entry's");
  assert.equal(wc.parent_id, "p1");
});

test("inputFromForm sends parent and menu order only for hierarchical types", () => {
  const f = formFromEntry(entry, draft);
  const flat = inputFromForm(f, { hierarchical: false });
  assert.equal("parent_id" in flat, false);
  assert.equal("menu_order" in flat, false);
  assert.equal(flat.author, "ann", "author survives a save");
  assert.deepEqual(inputFromForm(f, { hierarchical: true }).parent_id, "p1");
  assert.equal(inputFromForm(formFromEntry(entry, null), { hierarchical: false }).body, null);
});

test("sameForm ignores key and term order", () => {
  const a = formFromEntry(entry, null);
  const b = { ...a, term_ids: ["t1", "t2"], fields: { tagline: "hi" } };
  assert.equal(sameForm(a, b), true);
  assert.equal(sameForm(a, { ...a, title: "x" }), false);
  assert.equal(sameForm(a, { ...a, body: undefined }), true);
});

test("routeErrors lands spine and field paths, and falls back to the form", () => {
  const labels: Record<string, string> = { "faq.q1.question": "Question", rating: "Rating" };
  const r = routeErrors([
    { field: "title", code: "required", message: "is required" },
    { field: "fields.faq.q1.question", code: "required", message: "is required" },
    { field: "fields.rating", message: "must be a number" },
    { field: "fields.faq.gone.question", message: "is required" },
    { field: "term_ids", message: "names an unknown term" },
  ], (p) => labels[p], renderedSpine({ templates: ["default"], hierarchical: false }));
  assert.deepEqual(r.spine, { title: "Title is required." });
  assert.deepEqual(r.fields, { "faq.q1.question": "Question is required.", rating: "Rating must be a number." });
  assert.deepEqual(r.form, ["fields.faq.gone.question: is required", "term_ids: names an unknown term"]);
});

test("routeErrors places spine errors only on inputs the editor renders", () => {
  const flat = renderedSpine({ templates: ["default"], hierarchical: false });
  assert.deepEqual([...flat].sort(), ["body", "excerpt", "slug", "title"]);
  const errs = [
    { field: "template", message: "is not supported" },
    { field: "parent_id", message: "names an unknown entry" },
    { field: "fields.layout.b1", message: "is not a block" },
  ];
  const r = routeErrors(errs, () => undefined, flat);
  assert.deepEqual(r.spine, {});
  assert.deepEqual(r.form, ["Template is not supported.", "Parent names an unknown entry.", "fields.layout.b1: is not a block"]);
  const full = routeErrors(errs, () => undefined, renderedSpine({ templates: ["default", "wide"], hierarchical: true }));
  assert.deepEqual(full.spine, { template: "Template is not supported.", parent_id: "Parent names an unknown entry." });
  assert.deepEqual(full.form, ["fields.layout.b1: is not a block"]);
});

test("clearFieldErrors drops a key's errors and those below it", () => {
  assert.deepEqual(clearFieldErrors({ faq: "a", "faq.q1.question": "b", faqs: "c", rating: "d" }, "faq"), { faqs: "c", rating: "d" });
});

test("sentence turns a fragment into a sentence", () => {
  assert.equal(sentence("Title", "is required"), "Title is required.");
  assert.equal(sentence("Title", "Already taken."), "Already taken.");
  assert.equal(sentence("Title", "Already taken"), "Already taken.");
  assert.equal(sentence("Title", ""), "Title is not valid.");
});
