import { test } from "node:test";
import assert from "node:assert/strict";
import { asDoc, cleanDoc, safeHref } from "./richtext.ts";

test("safeHref mirrors the server", () => {
  for (const ok of ["#top", "/about", "https://example.org", "http://x.y", "mailto:a@b.c", "tel:+15551234"]) {
    assert.equal(safeHref(ok), true, ok);
  }
  for (const bad of ["", "//evil.example", "javascript:alert(1)", "https://", "ftp://x", "a b", "/a\\b", "data:text/html,x"]) {
    assert.equal(safeHref(bad), false, bad);
  }
});

test("cleanDoc drops null attributes and empty attrs", () => {
  const raw = {
    type: "doc",
    content: [
      { type: "heading", attrs: { level: 2, textAlign: null }, content: [{ type: "text", text: "Hi" }] },
      {
        type: "paragraph", attrs: { textAlign: null },
        content: [{ type: "text", text: "go", marks: [{ type: "link", attrs: { href: "/x", target: null, rel: null, class: null, entryID: null } }] }],
      },
    ],
  };
  assert.deepEqual(cleanDoc(raw), {
    type: "doc",
    content: [
      { type: "heading", attrs: { level: 2 }, content: [{ type: "text", text: "Hi" }] },
      { type: "paragraph", content: [{ type: "text", text: "go", marks: [{ type: "link", attrs: { href: "/x" } }] }] },
    ],
  });
});

test("asDoc", () => {
  assert.deepEqual(asDoc({ type: "doc", content: [] }), { type: "doc", content: [] });
  assert.equal(asDoc("plain"), null);
  assert.equal(asDoc(null), null);
});
