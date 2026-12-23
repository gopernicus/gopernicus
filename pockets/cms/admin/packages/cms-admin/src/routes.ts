// The admin's route table and the pure path handling the router runs on.
// Paths here are relative to the admin's base path ("/content/article/abc",
// never "/admin/content/article/abc"). Content types live under /content and
// /settings, so no type slug collides with a fixed screen, the server's /api
// and /preview, or the /plugins prefix slice 5's plugin screens take.

import type { EntryListStatus } from "@gopernicus/cms-client";

/** Where the admin is. Rows for screens not built yet render Not found. */
export type Route =
  | { name: "home" }
  | { name: "list"; type: string }
  | { name: "new"; type: string }
  | { name: "edit"; type: string; id: string }
  | { name: "settings"; type: string }
  | { name: "media" }
  | { name: "tags" }
  | { name: "menus" }
  | { name: "menu"; id: string }
  | { name: "inquiries" }
  | { name: "inquiry"; id: string }
  | { name: "plugin"; plugin: string; path: string }
  | { name: "notFound"; path: string };

/**
 * One row of the route table: a pattern of literal and ":param" segments. A
 * final "*" segment matches the rest of the path (none or more segments),
 * passed as the "*" param as it came (still percent-encoded), without a
 * leading slash.
 */
export interface RouteRow {
  pattern: string;
  route(params: Readonly<Record<string, string>>): Route;
}

/** The admin's routes, tried in order: the first match wins. */
export const routeTable: readonly RouteRow[] = [
  { pattern: "/", route: () => ({ name: "home" }) },
  { pattern: "/content/:type", route: (p) => ({ name: "list", type: p["type"]! }) },
  { pattern: "/content/:type/new", route: (p) => ({ name: "new", type: p["type"]! }) },
  { pattern: "/content/:type/:id", route: (p) => ({ name: "edit", type: p["type"]!, id: p["id"]! }) },
  { pattern: "/settings/:type", route: (p) => ({ name: "settings", type: p["type"]! }) },
  { pattern: "/media", route: () => ({ name: "media" }) },
  { pattern: "/tags", route: () => ({ name: "tags" }) },
  { pattern: "/menus", route: () => ({ name: "menus" }) },
  { pattern: "/menus/:id", route: (p) => ({ name: "menu", id: p["id"]! }) },
  { pattern: "/inquiries", route: () => ({ name: "inquiries" }) },
  { pattern: "/inquiries/:id", route: (p) => ({ name: "inquiry", id: p["id"]! }) },
  { pattern: "/plugins/:plugin/*", route: (p) => ({ name: "plugin", plugin: p["plugin"]!, path: p["*"]! }) },
];

/** Paths under the base that belong to the cms server, never to the app. */
const serverPrefixes = ["/api", "/preview"];

/** Matches a relative path against the table; Not found when nothing matches. */
export function matchRoute(path: string, table: readonly RouteRow[] = routeTable): Route {
  const segments = split(path);
  for (const row of table) {
    let pattern = split(row.pattern);
    const params: Record<string, string> = {};
    if (pattern[pattern.length - 1] === "*") {
      pattern = pattern.slice(0, -1);
      if (segments.length < pattern.length) continue;
      params["*"] = segments.slice(pattern.length).join("/");
    } else if (pattern.length !== segments.length) continue;
    const ok = pattern.every((p, i) => {
      const s = segments[i]!;
      if (p.startsWith(":")) {
        try {
          params[p.slice(1)] = decodeURIComponent(s);
        } catch {
          return false;
        }
        return true;
      }
      return p === s;
    });
    if (ok) return row.route(params);
  }
  return { name: "notFound", path };
}

/** The relative path of a route. */
export function routePath(route: Route): string {
  const e = encodeURIComponent;
  switch (route.name) {
    case "home":
      return "/";
    case "list":
      return `/content/${e(route.type)}`;
    case "new":
      return `/content/${e(route.type)}/new`;
    case "edit":
      return `/content/${e(route.type)}/${e(route.id)}`;
    case "settings":
      return `/settings/${e(route.type)}`;
    case "media":
    case "tags":
    case "menus":
    case "inquiries":
      return `/${route.name}`;
    case "menu":
      return `/menus/${e(route.id)}`;
    case "inquiry":
      return `/inquiries/${e(route.id)}`;
    case "plugin":
      return `/plugins/${e(route.plugin)}${route.path ? "/" + route.path : ""}`;
    case "notFound":
      return route.path;
  }
}

/** An entry list's filters, which live in its URL query so Back restores them. */
export interface ListFilters {
  q: string;
  status: "" | EntryListStatus;
  order: string;
}

/**
 * The filters in a list's query string; an unknown status is any, an unknown
 * order the first of orders. "pending" takes no search or order, so they read
 * as empty and the first of orders.
 */
export function listFilters(search: string, orders: readonly string[]): ListFilters {
  const p = new URLSearchParams(search);
  const status = p.get("status");
  const order = p.get("order");
  const pending = status === "pending";
  return {
    q: pending ? "" : (p.get("q") ?? "").trim(),
    status: status === "draft" || status === "published" || pending ? status : "",
    order: !pending && order !== null && orders.includes(order) ? order : orders[0] ?? "",
  };
}

/** The query string ("" or "?…") of a list's filters; empty filters, the first of orders, and search and order with "pending" are left out. */
export function listSearch(f: ListFilters, orders: readonly string[]): string {
  const p = new URLSearchParams();
  const pending = f.status === "pending";
  if (f.q && !pending) p.set("q", f.q);
  if (f.status) p.set("status", f.status);
  if (f.order && f.order !== orders[0] && !pending) p.set("order", f.order);
  const s = p.toString();
  return s ? "?" + s : "";
}

/** The media library's filename search in its query string, trimmed; "" when none. */
export function mediaQuery(search: string): string {
  return (new URLSearchParams(search).get("q") ?? "").trim();
}

/** The media library's query string ("" or "?q=…") for a filename search. */
export function mediaSearch(q: string): string {
  const t = q.trim();
  return t ? "?" + new URLSearchParams({ q: t }).toString() : "";
}

/** A base path without a trailing slash; "/" and "" both mean the site root (""). */
export function normalizeBase(basePath: string): string {
  const b = trimTrailingSlashes(basePath);
  return b === "" ? "" : b.startsWith("/") ? b : "/" + b;
}

/** The absolute URL path of a relative app path. */
export function absolutePath(base: string, path: string): string {
  return normalizeBase(base) + (path.startsWith("/") ? path : "/" + path);
}

/**
 * The app path of an absolute URL path, or null when it is outside the base,
 * or under the server's own /api and /preview routes there.
 */
export function appPath(base: string, pathname: string): string | null {
  const b = normalizeBase(base);
  let rest: string;
  if (pathname === b) rest = "/";
  else if (pathname.startsWith(b + "/")) rest = pathname.slice(b.length);
  else return null;
  if (serverPrefixes.some((p) => rest === p || rest.startsWith(p + "/"))) return null;
  return rest;
}

function split(path: string): string[] {
  return path.split("/").filter((s) => s !== "");
}

/** s without its trailing slashes; a loop, not a regex, so it stays linear. */
function trimTrailingSlashes(s: string): string {
  let end = s.length;
  while (end > 0 && s.charCodeAt(end - 1) === 47) end--;
  return s.slice(0, end);
}
