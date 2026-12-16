import { test } from "node:test";
import assert from "node:assert/strict";
import { fieldValuesReducer, initFieldValues } from "./state.ts";
import { formMessage } from "./errors.ts";

test("set marks dirty and undefined removes the key", () => {
  let s = initFieldValues({ title: "A", n: 1 });
  s = fieldValuesReducer(s, { type: "set", key: "title", value: "B" });
  assert.equal(s.dirty, true);
  s = fieldValuesReducer(s, { type: "set", key: "title", value: "A" });
  assert.equal(s.dirty, false, "back to the initial value is clean");
  s = fieldValuesReducer(s, { type: "set", key: "n", value: undefined });
  assert.deepEqual(s.values, { title: "A" });
  assert.equal(s.dirty, true);
  s = fieldValuesReducer(s, { type: "reset", values: s.values });
  assert.equal(s.dirty, false);
});

test("dirty ignores key order", () => {
  let s = initFieldValues({ link: { href: "/a", label: "A" } });
  s = fieldValuesReducer(s, { type: "set", key: "link", value: { label: "A", href: "/a" } });
  assert.equal(s.dirty, false);
});

test("formMessage reads API errors structurally", () => {
  const e = Object.assign(new Error('field "hero" is required'), { name: "CmsApiError", fields: [] });
  assert.equal(formMessage(e), 'field "hero" is required');
  const f = Object.assign(new Error("bad"), { name: "CmsApiError", fields: [{ field: "title", message: "too long" }] });
  assert.equal(formMessage(f), "bad\ntitle: too long");
  assert.equal(formMessage("x"), "The save failed.");
});
