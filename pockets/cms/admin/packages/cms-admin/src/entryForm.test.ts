import { test } from "node:test";
import assert from "node:assert/strict";
import type { Draft, Entry } from "@gopernicus/cms-client";
import { adoptSaved, clearFieldErrors, docText, formFromEntry, inputFromForm, renderedSpine, routeErrors, sameForm, sentence, titleSlug, unsavedValues } from "./entryForm.ts";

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

test("unsavedValues lists what differs, as text to copy", () => {
  const saved = formFromEntry(entry, null);
  const form = {
    ...saved,
    title: "About us",
    body: { type: "doc", content: [{ type: "heading", content: [{ type: "text", text: "Hi" }] }, { type: "paragraph", content: [{ type: "text", text: "Two " }, { type: "text", text: "parts" }] }] },
    fields: { tagline: "hi", faq: [{ id: "a", question: "Q?" }] },
    term_ids: ["t1", "t3"],
  };
  const fields = [{ key: "faq", label: "FAQ", kind: "list" }, { key: "tagline", label: "Tagline", kind: "text" }] as const;
  const got = unsavedValues(form, saved, { fields: fields as never }, (id) => `term ${id}`);
  assert.deepEqual(got.map((v) => [v.key, v.label]), [["title", "Title"], ["body", "Body"], ["term_ids", "Categories and tags"], ["fields.faq", "FAQ"]]);
  assert.equal(got[1]?.value, "Hi\nTwo parts");
  assert.equal(got[2]?.value, "term t1, term t3");
  assert.equal(got[3]?.value, JSON.stringify([{ id: "a", question: "Q?" }], null, 2));
  assert.deepEqual(unsavedValues(saved, saved, { fields: [] }, String), []);
});

test("docText reads nested blocks", () => {
  assert.equal(docText(undefined), "");
  assert.equal(docText({ type: "doc", content: [{ type: "bulletList", content: [{ type: "listItem", content: [{ type: "paragraph", content: [{ type: "text", text: "one" }] }] }] }] }), "one");
});

test("adoptSaved takes the server's plain values unless the editor changed them since, and flags the rest", () => {
  const base = formFromEntry(entry, null);
  const sent = { ...base, slug: "", title: "Sent title" };
  const saved = { ...sent, slug: "live-slug" };
  const untouched = adoptSaved(sent, saved, sent);
  assert.equal(untouched.form.slug, "live-slug");
  assert.equal(untouched.echo.slug, "live-slug");
  assert.equal(untouched.adjusted, false);

  const typedSince = adoptSaved(sent, saved, { ...sent, slug: "new-typing" });
  assert.equal(typedSince.form.slug, "new-typing", "an edit made after sending is kept");
  assert.equal(typedSince.echo.slug, "live-slug");

  const same = adoptSaved(sent, sent, sent);
  assert.equal(same.form, sent, "nothing to adopt keeps the form object");
  assert.equal(adoptSaved(sent, { ...sent, fields: { x: 1 } }, sent).adjusted, true);
  assert.equal(adoptSaved(sent, { ...sent, term_ids: [...sent.term_ids].reverse() }, sent).form, sent, "term order is not a difference");
});

test("titleSlug matches sdk.Slugify on golden vectors", () => {
  // Each pair's right side is sdk.Slugify's output, captured by running it.
  const vectors: [string, string][] = [
    ["Hello World", "hello-world"],
    ["  Café Résumé!  ", "cafe-resume"],
    ["Straße -- 2027", "strase-2027"],
    ["日本 Room 101", "room-101"],
    ["!!!", ""],
    ["a---b___c", "a-b-c"],
    ["Ünïcödé Ñandú Ça", "unicode-nandu-ca"],
    ["İstanbul", "istanbul"],
    ["ÀÉÎÕÜ ÿý", "aeiou-yy"],
    ["Q3 2026: Plans & Goals", "q3-2026-plans-goals"],
    ["-Leading and trailing-", "leading-and-trailing"],
    ["Æsir Øre Œuvre", "sir-re-uvre"],
    ["\u212A kelvin", "k-kelvin"],
  ];
  for (const [title, want] of vectors) assert.equal(titleSlug(title), want, title);
});
