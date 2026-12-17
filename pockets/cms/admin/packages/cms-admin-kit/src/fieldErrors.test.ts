import { test } from "node:test";
import assert from "node:assert/strict";
import type { BlockDef, Field } from "@gopernicus/cms-client";
import { errorsUnder, fieldAt, type FieldErrors } from "./fieldErrors.ts";
import type { Data } from "./tree.ts";

const text = (key: string, required = false): Field => ({ key, label: key, kind: "text", required });
const blocks: BlockDef[] = [
  { type: "callout", label: "Callout", fields: [text("title", true)] },
  { type: "section", label: "Section", fields: [text("heading"), { key: "content", label: "Content", kind: "blocks", required: false, blocks: ["callout"] }] },
];
const fields: Field[] = [
  text("tagline"),
  { key: "cta", label: "CTA", kind: "link", required: false },
  { key: "faq", label: "FAQ", kind: "list", required: false, fields: [text("question", true)] },
  { key: "layout", label: "Layout", kind: "blocks", required: false },
];
const values: Data = {
  faq: [{ id: "q1", data: { question: "" } }],
  layout: [{ id: "s1", type: "section", data: { content: [{ id: "c1", type: "callout", data: {} }] } }],
} as unknown as Data;

test("errorsUnder re-roots the errors below a prefix and drops the rest", () => {
  const errors: FieldErrors = { "faq.q1.question": "is required", faq: "too many", "faqs.x.y": "other", tagline: "too long" };
  assert.deepEqual(errorsUnder(errors, "faq"), { "q1.question": "is required" });
  assert.equal(errorsUnder(errors, "tagline"), undefined);
  assert.equal(errorsUnder(undefined, "faq"), undefined);
});

test("errors route down the tree the way FieldList hands them on", () => {
  // The entry's FieldList → the layout blocks editor → the section's FieldList
  // → its content blocks editor → the callout's FieldList.
  const entry: FieldErrors = { "layout.s1.content.c1.title": "is required" };
  const layout = errorsUnder(entry, "layout");
  const section = errorsUnder(layout, "s1");
  const content = errorsUnder(section, "content");
  const callout = errorsUnder(content, "c1");
  assert.deepEqual(callout, { title: "is required" });
  assert.equal(callout?.["title"], "is required");
  // A list item's field.
  assert.deepEqual(errorsUnder(errorsUnder({ "faq.q1.question": "m" }, "faq"), "q1"), { question: "m" });
});

test("fieldAt finds top-level, list-item and nested block fields", () => {
  assert.ok(fieldAt("tagline", fields, values, blocks));
  assert.ok(fieldAt("cta", fields, values, blocks));
  assert.equal(fieldAt("faq.q1.question", fields, values, blocks)?.key, "question");
  assert.equal(fieldAt("layout.s1.content.c1.title", fields, values, blocks)?.required, true);
});

test("fieldAt refuses paths no editor renders", () => {
  assert.equal(fieldAt("nope", fields, values, blocks), undefined);
  assert.equal(fieldAt("faq.q1", fields, values, blocks), undefined, "an item, not a field");
  assert.equal(fieldAt("faq.gone.question", fields, values, blocks), undefined, "a missing item");
  assert.equal(fieldAt("faq.q1.answer", fields, values, blocks), undefined, "an undeclared sub-field");
  assert.equal(fieldAt("cta.href", fields, values, blocks), undefined, "inside a non-container kind");
  assert.equal(fieldAt("layout.s1.content.c9.title", fields, values, blocks), undefined);
  assert.equal(fieldAt("faq.q1.question", fields, {}, blocks), undefined, "no value");
});
