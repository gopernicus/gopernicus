// The media library's upload queue: one row per chosen file, uploaded one at
// a time in the order chosen. A pure reducer, so the screen only runs what it
// says next.

import type { Asset } from "@gopernicus/cms-client";

export type UploadState = "waiting" | "uploading" | "done" | "failed";

/** Why a row failed. retry is false for a refusal the file itself causes. */
export interface UploadFailure {
  message: string;
  /** A 401: the session ended. It stops the queue. */
  signedOut: boolean;
  retry: boolean;
}

export interface UploadRow {
  key: string;
  file: File;
  state: UploadState;
  /** Set once done. */
  asset?: Asset;
  /** Set while failed. */
  failure?: UploadFailure;
}

export interface UploadQueue {
  rows: UploadRow[];
  /** A 401 stopped the queue: nothing starts until a row is retried. */
  stopped: boolean;
  /** Mints row keys. */
  seq: number;
}

export type UploadAction =
  /** Queues files; refusal(file) fails a row at once, without Retry. */
  | { type: "add"; files: readonly File[]; refusal(file: File): string | null }
  | { type: "start"; key: string }
  | { type: "done"; key: string; asset: Asset }
  | { type: "fail"; key: string; failure: UploadFailure }
  | { type: "retry"; key: string }
  | { type: "cancel"; key: string }
  /** An asset a done row holds changed (its alt text) or was deleted (null). */
  | { type: "asset"; id: string; asset: Asset | null };

export const emptyQueue: UploadQueue = { rows: [], stopped: false, seq: 0 };

export function uploadReducer(q: UploadQueue, a: UploadAction): UploadQueue {
  const set = (key: string, f: (r: UploadRow) => UploadRow) => q.rows.map((r) => (r.key === key ? f(r) : r));
  switch (a.type) {
    case "add": {
      let seq = q.seq;
      const added = a.files.map((file): UploadRow => {
        const key = `u${++seq}`;
        const refused = a.refusal(file);
        return refused
          ? { key, file, state: "failed", failure: { message: refused, signedOut: false, retry: false } }
          : { key, file, state: "waiting" };
      });
      return { ...q, rows: [...q.rows, ...added], seq };
    }
    case "start":
      return { ...q, rows: set(a.key, (r) => (r.state === "waiting" ? { ...r, state: "uploading" } : r)) };
    case "done":
      return { ...q, rows: set(a.key, (r) => ({ key: r.key, file: r.file, state: "done", asset: a.asset })) };
    case "fail":
      return { ...q, rows: set(a.key, (r) => ({ key: r.key, file: r.file, state: "failed", failure: a.failure })), stopped: q.stopped || a.failure.signedOut };
    case "retry":
      return { ...q, rows: set(a.key, (r) => (r.state === "failed" && r.failure?.retry ? { key: r.key, file: r.file, state: "waiting" } : r)), stopped: false };
    case "cancel":
      return { ...q, rows: q.rows.filter((r) => !(r.key === a.key && r.state === "waiting")) };
    case "asset":
      return {
        ...q,
        rows: a.asset === null
          ? q.rows.filter((r) => r.asset?.id !== a.id)
          : q.rows.map((r) => (r.asset?.id === a.id ? { ...r, asset: a.asset! } : r)),
      };
  }
}

/** The row to upload now: the first waiting one, while none is uploading and the queue runs. */
export function nextUpload(q: UploadQueue): UploadRow | undefined {
  if (q.stopped || q.rows.some((r) => r.state === "uploading")) return undefined;
  return q.rows.find((r) => r.state === "waiting");
}

/** True while a file waits or uploads: leaving would drop it. */
export function uploadsPending(q: UploadQueue): boolean {
  return q.rows.some((r) => r.state === "waiting" || r.state === "uploading");
}
