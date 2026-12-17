// Field errors keyed by path, each path relative to the value root of the
// FieldList that receives it. The server reports a refused write as
// `fields.faq.<itemId>.question`; the admin strips `fields.` and hands
// `faq.<itemId>.question` to the entry's FieldList, which hands
// `<itemId>.question` to the FAQ list editor, which hands `question` to that
// item's FieldList. Item and block IDs never hold a dot, so a dot always
// separates segments.

import type { BlockDef, Field } from "@gopernicus/cms-client";
import type { Block, Data, ListItem } from "./tree.ts";

/** Error messages by path, relative to a FieldList's value root. */
export type FieldErrors = Readonly<Record<string, string>>;

/**
 * The errors below prefix, re-rooted under it:
 * errorsUnder({"faq.a1.question": m}, "faq") is {"a1.question": m}. The error
 * for prefix itself is not included. Undefined when there are none.
 */
export function errorsUnder(errors: FieldErrors | undefined, prefix: string): FieldErrors | undefined {
  if (!errors) return undefined;
  const head = prefix + ".";
  let out: Record<string, string> | undefined;
  for (const [path, message] of Object.entries(errors)) {
    if (path.startsWith(head) && path.length > head.length) {
      (out ??= {})[path.slice(head.length)] = message;
    }
  }
  return out;
}

/**
 * The field a path names for these values: a top-level key, or a key inside
 * a list item or block that exists, found by its ID. Undefined when no editor
 * renders it; such an error belongs in a form-level message.
 */
export function fieldAt(path: string, fields: readonly Field[], values: Data | undefined, blocks: readonly BlockDef[]): Field | undefined {
  const [key, itemId, ...rest] = path.split(".");
  const f = fields.find((x) => x.key === key);
  if (!f || itemId === undefined) return f;
  if (rest.length === 0) return undefined;
  const value = values?.[f.key];
  if (!Array.isArray(value)) return undefined;
  const inner = rest.join(".");
  if (f.kind === "list") {
    const it = (value as unknown as ListItem[]).find((x) => x.id === itemId);
    return it && fieldAt(inner, f.fields ?? [], it.data, blocks);
  }
  if (f.kind === "blocks") {
    const b = (value as unknown as Block[]).find((x) => x.id === itemId);
    const def = b && blocks.find((d) => d.type === b.type);
    return def && fieldAt(inner, def.fields, b?.data, blocks);
  }
  return undefined;
}
