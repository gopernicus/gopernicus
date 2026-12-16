// The rich-text document rules the server enforces
// (pockets/cms/domain/content/richtext), mirrored for the editor.

import type { JsonValue } from "@gopernicus/cms-client";

/** Heading levels the server allows; level 1 is the page title. */
export const HEADING_LEVELS = [2, 3, 4] as const;

/** Mirrors richtext.SafeHref: fragments, root-relative paths, and http(s), mailto, tel URLs. */
export function safeHref(href: string): boolean {
  if (href === "") return false;
  for (const ch of href) {
    const c = ch.codePointAt(0) ?? 0;
    if (c < 0x20 || c === 0x7f || ch === " " || ch === "\\") return false;
  }
  if (href.startsWith("#")) return true;
  if (href.startsWith("/")) return !href.startsWith("//");
  const lower = href.toLowerCase();
  return ["https://", "http://", "mailto:", "tel:"].some((s) => lower.startsWith(s) && href.length > s.length);
}

/**
 * Cleans editor JSON for the wire: drops null and undefined attributes (TipTap
 * emits every declared attribute, set or not) and empty attrs objects. The
 * server drops attributes outside its allowlist itself.
 */
export function cleanDoc(node: JsonValue): JsonValue {
  if (Array.isArray(node)) return node.map(cleanDoc);
  if (!node || typeof node !== "object") return node;
  const out: Record<string, JsonValue> = {};
  for (const [k, v] of Object.entries(node)) {
    if (v === null || v === undefined) continue;
    if (k === "attrs" && v && typeof v === "object" && !Array.isArray(v)) {
      const attrs = Object.fromEntries(Object.entries(v).filter(([, a]) => a !== null && a !== undefined));
      if (Object.keys(attrs).length > 0) out[k] = attrs;
      continue;
    }
    out[k] = cleanDoc(v);
  }
  return out;
}

/** Reads a stored value as a document, or null when it is not one. */
export function asDoc(value: JsonValue | undefined): Record<string, JsonValue> | null {
  if (value && typeof value === "object" && !Array.isArray(value) && value["type"] === "doc") {
    return value as Record<string, JsonValue>;
  }
  return null;
}
