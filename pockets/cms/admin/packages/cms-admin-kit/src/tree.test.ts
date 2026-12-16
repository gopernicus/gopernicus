import { test } from "node:test";
import assert from "node:assert/strict";
import type { BlockDef, Field } from "@gopernicus/cms-client";
import {
  allowedBlocks, canNest, collectIds, duplicateBlock, duplicateListItem, insertAt,
  MAX_ITEM_ID_LENGTH, moveItem, newId, removeAt, type Block, type ListItem,
} from "./tree.ts";

const text = (key: string): Field => ({ key, label: key, kind: "text", required: false });
const blocks: BlockDef[] = [
  { type: "callout", label: "Callout", fields: [text("title")] },
  {
    type: "section", label: "Section",
    fields: [text("heading"), { key: "body", label: "Body", kind: "blocks", required: false, blocks: ["callout"] }],
  },
];
const slot: Field = { key: "layout", label: "Layout", kind: "blocks", required: false };

test("newId fits the server's item ID rule", () => {
  for (let i = 0; i < 50; i++) {
    const id = newId();
    assert.match(id, /^[A-Za-z0-9_-]+$/);
    assert.ok(id.length <= MAX_ITEM_ID_LENGTH);
  }
});

test("insert, move and remove return copies", () => {
  const a = ["a", "b", "c"];
  assert.deepEqual(insertAt(a, 1, "x"), ["a", "x", "b", "c"]);
  assert.deepEqual(insertAt(a, 99, "x"), ["a", "b", "c", "x"]);
  assert.deepEqual(moveItem(a, 0, 2), ["b", "c", "a"]);
  assert.deepEqual(moveItem(a, 2, 0), ["c", "a", "b"]);
  assert.deepEqual(moveItem(a, 0, 3), ["a", "b", "c"], "out of range is a no-op");
  assert.deepEqual(moveItem(a, -1, 0), ["a", "b", "c"]);
  assert.deepEqual(removeAt(a, 1), ["a", "c"]);
  assert.deepEqual(a, ["a", "b", "c"], "the input is never mutated");
});

test("canNest follows the server's depth limit", () => {
  assert.equal(canNest(1), true);
  assert.equal(canNest(4), true);
  assert.equal(canNest(5), false);
});

test("duplicating a block re-mints every nested ID and deep-copies data", () => {
  const tree: Block[] = [{
    id: "s1", type: "section",
    data: { heading: "Hi", body: [{ id: "c1", type: "callout", data: { title: "One" } }] as never },
  }];
  const out = duplicateBlock(tree, 0, blocks);
  assert.equal(out.length, 2);
  const ids = collectIds(out as never, slot, blocks);
  assert.equal(ids.length, 4);
  assert.equal(new Set(ids).size, 4, "IDs are unique across the whole tree");
  assert.equal(out[1]?.data?.["heading"], "Hi");
  ((out[1]?.data?.["body"] as unknown as Block[])[0]!.data as Record<string, unknown>)["title"] = "Changed";
  assert.equal(((tree[0]!.data!["body"] as unknown as Block[])[0]!.data as Record<string, unknown>)["title"], "One");
});

test("duplicating a list item re-mints its ID and nested block IDs", () => {
  const fields: Field[] = [text("name"), { key: "extra", label: "Extra", kind: "blocks", required: false }];
  const items: ListItem[] = [{ id: "i1", data: { name: "A", extra: [{ id: "b1", type: "callout" }] as never } }];
  const out = duplicateListItem(items, 0, fields, blocks);
  const list: Field = { key: "people", label: "People", kind: "list", required: false, fields };
  const ids = collectIds(out as never, list, blocks);
  assert.equal(new Set(ids).size, 4);
  assert.ok(!ids.slice(2).includes("i1") && !ids.slice(2).includes("b1"));
});

test("allowedBlocks honors the slot's allow-list", () => {
  assert.deepEqual(allowedBlocks(slot, blocks).map((b) => b.type), ["callout", "section"]);
  assert.deepEqual(allowedBlocks({ ...slot, blocks: ["callout"] }, blocks).map((b) => b.type), ["callout"]);
});
