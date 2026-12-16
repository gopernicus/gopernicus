import { test } from "node:test";
import assert from "node:assert/strict";
import { asLink, dateToInput, inputToDate, isZeroLink, linkToValue, parseNumber } from "./values.ts";

test("dates round-trip through datetime-local in the local zone", () => {
  const local = "2026-12-16T09:30";
  const wire = inputToDate(local);
  assert.ok(wire);
  assert.match(wire!, /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/, "RFC 3339 UTC without milliseconds");
  assert.equal(dateToInput(wire), local);
  assert.equal(new Date(wire!).getTime(), new Date(local).getTime());
});

test("empty and bad dates are unset", () => {
  assert.equal(inputToDate(""), undefined);
  assert.equal(dateToInput(""), "");
  assert.equal(dateToInput("not a date"), "");
  assert.equal(dateToInput(null), "");
});

test("numbers", () => {
  assert.equal(parseNumber("42"), 42);
  assert.equal(parseNumber("-1.5"), -1.5);
  assert.equal(parseNumber(""), undefined);
  assert.equal(parseNumber("abc"), undefined);
});

test("links: zero is unset, empty members drop", () => {
  assert.equal(isZeroLink({ label: "x" }), true);
  assert.equal(linkToValue({ href: " ", label: "x" }), undefined);
  assert.deepEqual(linkToValue({ href: "/about", label: "", newTab: false }), { href: "/about" });
  assert.deepEqual(linkToValue({ entryID: "e1", newTab: true }), { entryID: "e1", newTab: true });
  assert.deepEqual(asLink({ href: "/a", newTab: true, extra: 1 }), { href: "/a", newTab: true });
  assert.deepEqual(asLink(null), {});
});
