// Value coercion between the admin API's wire shapes and form controls.

import type { JsonValue } from "@gopernicus/cms-client";

/** A link field's value (content.Link): an href, an internal entry, or both. */
export interface LinkValue {
  href?: string;
  entryID?: string;
  label?: string;
  newTab?: boolean;
}

/**
 * Formats an RFC 3339 instant for <input type="datetime-local">, in the
 * browser's time zone. An empty or unparseable value yields "".
 */
export function dateToInput(value: JsonValue | undefined): string {
  if (typeof value !== "string" || value === "") return "";
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/**
 * Reads a datetime-local value (the browser's wall-clock time) as an RFC 3339
 * UTC instant, the form the server requires. Empty input yields undefined.
 */
export function inputToDate(input: string): string | undefined {
  if (input === "") return undefined;
  const d = new Date(input);
  if (Number.isNaN(d.getTime())) return undefined;
  return d.toISOString().replace(/\.\d{3}Z$/, "Z");
}

/** Reads a number input; empty or non-finite input yields undefined. */
export function parseNumber(input: string): number | undefined {
  if (input.trim() === "") return undefined;
  const n = Number(input);
  return Number.isFinite(n) ? n : undefined;
}

/** Reports whether a link points nowhere (content.Link.IsZero). */
export function isZeroLink(v: LinkValue | undefined): boolean {
  return !v || (!(v.href ?? "").trim() && !(v.entryID ?? "").trim());
}

/** Reads a stored value as a link, tolerating null and non-objects. */
export function asLink(value: JsonValue | undefined): LinkValue {
  if (!value || typeof value !== "object" || Array.isArray(value)) return {};
  const v = value as Record<string, JsonValue>;
  const out: LinkValue = {};
  if (typeof v["href"] === "string") out.href = v["href"];
  if (typeof v["entryID"] === "string") out.entryID = v["entryID"];
  if (typeof v["label"] === "string") out.label = v["label"];
  if (v["newTab"] === true) out.newTab = true;
  return out;
}

/** Writes a link for the wire: a zero link is undefined (unset), empty members are dropped. */
export function linkToValue(v: LinkValue): JsonValue | undefined {
  if (isZeroLink(v)) return undefined;
  const out: Record<string, JsonValue> = {};
  if (v.href) out["href"] = v.href;
  if (v.entryID) out["entryID"] = v.entryID;
  if (v.label) out["label"] = v.label;
  if (v.newTab) out["newTab"] = true;
  return out;
}
