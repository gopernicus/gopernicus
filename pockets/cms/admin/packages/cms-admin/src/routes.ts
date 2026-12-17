// The admin's route table and the pure path handling the router runs on.
// Paths here are relative to the admin's base path ("/articles/abc", never
// "/admin/articles/abc"). Slice 5's plugin screens add rows to the table.

/** Where the admin is. */
export type Route =
  | { name: "home" }
  | { name: "list"; type: string }
  | { name: "new"; type: string }
  | { name: "edit"; type: string; id: string }
  | { name: "notFound"; path: string };

/** One row of the route table: a pattern of literal and ":param" segments. */
export interface RouteRow {
  pattern: string;
  route(params: Readonly<Record<string, string>>): Route;
}

/** The admin's routes, tried in order: the first match wins. */
export const routeTable: readonly RouteRow[] = [
  { pattern: "/", route: () => ({ name: "home" }) },
  { pattern: "/:type", route: (p) => ({ name: "list", type: p["type"]! }) },
  { pattern: "/:type/new", route: (p) => ({ name: "new", type: p["type"]! }) },
  { pattern: "/:type/:id", route: (p) => ({ name: "edit", type: p["type"]!, id: p["id"]! }) },
];

/** Paths under the base that belong to the cms server, never to the app. */
const serverPrefixes = ["/api", "/preview"];

/** Matches a relative path against the table; Not found when nothing matches. */
export function matchRoute(path: string, table: readonly RouteRow[] = routeTable): Route {
  const segments = split(path);
  for (const row of table) {
    const pattern = split(row.pattern);
    if (pattern.length !== segments.length) continue;
    const params: Record<string, string> = {};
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
      return `/${e(route.type)}`;
    case "new":
      return `/${e(route.type)}/new`;
    case "edit":
      return `/${e(route.type)}/${e(route.id)}`;
    case "notFound":
      return route.path;
  }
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
