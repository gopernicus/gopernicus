// Start-up decisions, kept pure so they are tested without a browser: where a
// 401 sends the editor, and which screen a failed schema load shows.

import type { ContractFit } from "@gopernicus/cms-client";

/** What a failed start-up shows. */
export type BootFailure =
  | { kind: "signedOut" }
  | { kind: "denied"; message: string }
  | { kind: "error"; message: string };

/** What the contract check shows: nothing, a warning bar, or a blocking screen. */
export type ContractNotice =
  | { kind: "none" }
  | { kind: "warn"; server: string; client: string }
  | { kind: "block"; server: string; client: string };

/**
 * The login URL with return_to set to the path the editor was on, so the
 * login page can send them back. An existing query on loginUrl is kept.
 */
export function loginHref(loginUrl: string, returnTo: string, origin: string): string {
  const u = new URL(loginUrl, origin);
  u.searchParams.set("return_to", returnTo);
  // Keep a same-origin login URL relative, as the host wrote it.
  return u.origin === origin ? u.pathname + u.search + u.hash : u.href;
}

/** Classifies a failed schema load. 403 is never a login: the editor is signed in but not allowed. */
export function classifyFailure(err: unknown): BootFailure {
  const status = statusOf(err);
  if (status === 401) return { kind: "signedOut" };
  const message = err instanceof Error && err.message ? err.message : "The admin could not load.";
  if (status === 403) return { kind: "denied", message };
  return { kind: "error", message };
}

/** Maps a contract comparison to what the admin shows. */
export function contractNotice(fit: ContractFit, server: string, client: string): ContractNotice {
  switch (fit) {
    case "match":
      return { kind: "none" };
    case "minor":
      return { kind: "warn", server, client };
    case "major":
      return { kind: "block", server, client };
  }
}

/** The HTTP status of a CmsApiError, read structurally; undefined for anything else. */
export function statusOf(err: unknown): number | undefined {
  if (err instanceof Error && err.name === "CmsApiError") {
    const s = (err as Error & { status?: unknown }).status;
    if (typeof s === "number") return s;
  }
  return undefined;
}

/**
 * Where the preview lives when the host does not say: the cms mounts it beside
 * the admin API, so "/admin/api" previews at "/admin/preview". Only right
 * when apiBase is {adminPath}/api; a host that moves the API must set
 * previewBase.
 */
export function defaultPreviewBase(apiBase: string): string {
  let end = apiBase.length;
  while (end > 0 && apiBase.charCodeAt(end - 1) === 47) end--;
  const api = apiBase.slice(0, end);
  return (api.endsWith("/api") ? api.slice(0, -4) : api) + "/preview";
}
