// The client-side check an admin runs before it uploads a file. The server
// decides in the end: it sniffs the bytes and enforces its own cap, so a file
// this passes can still be refused (400 or 413).

import type { Capabilities } from "./types.ts";

/** The parts of a File the check reads. */
export interface UploadCandidate {
  size: number;
  /** The browser's guess from the name; "" when it has none. */
  type: string;
}

/**
 * Why the server would refuse file, or null when it may go up: an empty file,
 * one larger than capabilities.upload.max_bytes, or one whose browser-known
 * type is outside allowed_types. An unknown type ("") is left to the server.
 * Without an upload policy (a server before contract 0.8) only emptiness is
 * checked.
 */
export function uploadRefusal(file: UploadCandidate, capabilities: Pick<Capabilities, "upload"> | undefined): string | null {
  if (file.size === 0) return "The file is empty.";
  const policy = capabilities?.upload;
  if (!policy) return null;
  if (policy.max_bytes > 0 && file.size > policy.max_bytes) {
    return `The file is larger than the ${formatBytes(policy.max_bytes)} upload limit.`;
  }
  const type = baseType(file.type);
  if (type && policy.allowed_types.length > 0 && !policy.allowed_types.some((t) => baseType(t) === type)) {
    return `Files of type ${type} can't be uploaded. Allowed: ${policy.allowed_types.join(", ")}.`;
  }
  return null;
}

/** "512 bytes", "12.5 KB", "32 MB": binary multiples, at most one decimal. */
export function formatBytes(n: number): string {
  if (n < 1024) return `${n} ${n === 1 ? "byte" : "bytes"}`;
  const units = ["KB", "MB", "GB"];
  let v = n / 1024;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${Number.isInteger(v) ? v : v.toFixed(1).replace(/\.0$/, "")} ${units[i]}`;
}

/** A media type without parameters, lowercased: "image/png; x=y" → "image/png". */
function baseType(t: string): string {
  return (t.split(";")[0] ?? "").trim().toLowerCase();
}
