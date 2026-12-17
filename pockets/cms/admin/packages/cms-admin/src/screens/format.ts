// Small display helpers the screens share.

import type { EntryStatus } from "@gopernicus/cms-client";

const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });
const time = new Intl.DateTimeFormat(undefined, { timeStyle: "short" });

/** "Dec 17, 2026, 10:42 AM" in the editor's locale and zone. */
export function formatDateTime(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : dateTime.format(d);
}

/** "10:42 AM", for save confirmations. */
export function formatTime(d: Date): string {
  return time.format(d);
}

export function statusLabel(s: EntryStatus): string {
  return s === "published" ? "Published" : "Draft";
}
