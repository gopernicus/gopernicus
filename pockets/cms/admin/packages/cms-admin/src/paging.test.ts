import { test } from "node:test";
import assert from "node:assert/strict";
import { appendUnseen } from "./paging.ts";

test("appendUnseen drops rows already listed, keeping order", () => {
  const a = { id: "a" }, b = { id: "b" }, c = { id: "c" };
  assert.deepEqual(appendUnseen([a, b], [b, c]), [a, b, c]);
  assert.deepEqual(appendUnseen([], [a, a]), [a]);
  assert.deepEqual(appendUnseen([a], []), [a]);
});
