// Pure operations on the structured values the server stores for list and
// blocks fields (pockets/cms/domain/content/blocks.go): a list is an array of
// {id, data} items, a blocks slot an array of {id, type, data} blocks. Every
// item ID is unique across one field's whole tree.

import type { BlockDef, Field, JsonValue } from "@gopernicus/cms-client";

/** How deep blocks and list fields may nest (content.MaxNestingDepth). */
export const MAX_NESTING_DEPTH = 4;

/** Longest item ID the server accepts (content.maxItemIDLen). */
export const MAX_ITEM_ID_LENGTH = 64;

export type Data = Record<string, JsonValue>;

export interface ListItem {
  id: string;
  data?: Data;
}

export interface Block {
  id: string;
  type: string;
  data?: Data;
}

/** Mints a new item ID: a UUID, which fits the server's [A-Za-z0-9_-]{1,64}. */
export function newId(): string {
  return crypto.randomUUID();
}

/** Reports whether a list or blocks field may sit at this depth (1 = top level). */
export function canNest(depth: number): boolean {
  return depth <= MAX_NESTING_DEPTH;
}

/** Returns a copy of items with item inserted at index (clamped). */
export function insertAt<T>(items: readonly T[], index: number, item: T): T[] {
  const i = Math.max(0, Math.min(index, items.length));
  return [...items.slice(0, i), item, ...items.slice(i)];
}

/** Returns a copy of items with the item at from moved to to; out-of-range moves return items unchanged. */
export function moveItem<T>(items: readonly T[], from: number, to: number): T[] {
  if (from === to || from < 0 || to < 0 || from >= items.length || to >= items.length) {
    return [...items];
  }
  const out = [...items];
  const [moved] = out.splice(from, 1);
  out.splice(to, 0, moved as T);
  return out;
}

/** Returns a copy of items without the item at index. */
export function removeAt<T>(items: readonly T[], index: number): T[] {
  return items.filter((_, i) => i !== index);
}

/** Returns a copy of items with a deep copy of the item at index inserted after it, every ID re-minted. */
export function duplicateBlock(items: readonly Block[], index: number, blocks: readonly BlockDef[]): Block[] {
  const b = items[index];
  if (!b) return [...items];
  return insertAt(items, index + 1, reMintBlock(b, blocks));
}

/** Returns a copy of items with a deep copy of the list item at index inserted after it, every ID re-minted. */
export function duplicateListItem(items: readonly ListItem[], index: number, fields: readonly Field[], blocks: readonly BlockDef[]): ListItem[] {
  const it = items[index];
  if (!it) return [...items];
  return insertAt(items, index + 1, reMintItem(it, fields, blocks));
}

function reMintBlock(b: Block, blocks: readonly BlockDef[]): Block {
  const def = blocks.find((d) => d.type === b.type);
  const out: Block = { id: newId(), type: b.type };
  if (b.data) out.data = def ? reMintData(b.data, def.fields, blocks) : structuredClone(b.data);
  return out;
}

function reMintItem(it: ListItem, fields: readonly Field[], blocks: readonly BlockDef[]): ListItem {
  const out: ListItem = { id: newId() };
  if (it.data) out.data = reMintData(it.data, fields, blocks);
  return out;
}

/** Deep-copies data, re-minting the IDs of every nested list item and block. */
export function reMintData(data: Data, fields: readonly Field[], blocks: readonly BlockDef[]): Data {
  const out: Data = {};
  for (const [key, value] of Object.entries(data)) {
    const f = fields.find((x) => x.key === key);
    if (f?.kind === "list" && Array.isArray(value)) {
      out[key] = (value as unknown as ListItem[]).map((it) => reMintItem(it, f.fields ?? [], blocks)) as unknown as JsonValue;
    } else if (f?.kind === "blocks" && Array.isArray(value)) {
      out[key] = (value as unknown as Block[]).map((b) => reMintBlock(b, blocks)) as unknown as JsonValue;
    } else {
      out[key] = structuredClone(value);
    }
  }
  return out;
}

/** Collects every item ID in a list or blocks value, depth first. */
export function collectIds(value: JsonValue | undefined, field: Field, blocks: readonly BlockDef[]): string[] {
  const ids: string[] = [];
  walk(value, field);
  return ids;

  function walk(v: JsonValue | undefined, f: Field): void {
    if (!Array.isArray(v)) return;
    if (f.kind === "list") {
      for (const it of v as unknown as ListItem[]) {
        ids.push(it.id);
        walkData(it.data, f.fields ?? []);
      }
    } else if (f.kind === "blocks") {
      for (const b of v as unknown as Block[]) {
        ids.push(b.id);
        walkData(b.data, blocks.find((d) => d.type === b.type)?.fields ?? []);
      }
    }
  }
  function walkData(d: Data | undefined, fields: readonly Field[]): void {
    if (!d) return;
    for (const f of fields) walk(d[f.key], f);
  }
}

/** The block defs a blocks field may hold: its allow-list, or every registered block when the list is empty. */
export function allowedBlocks(field: Field, blocks: readonly BlockDef[]): BlockDef[] {
  const allow = field.blocks ?? [];
  return allow.length === 0 ? [...blocks] : blocks.filter((b) => allow.includes(b.type));
}
