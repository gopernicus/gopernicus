import { test } from "node:test";
import assert from "node:assert/strict";
import { absolutePath, appPath, matchRoute, normalizeBase, routePath, routeTable, type Route } from "./routes.ts";

test("matchRoute maps every route and falls back to Not found", () => {
  assert.deepEqual(matchRoute("/"), { name: "home" });
  assert.deepEqual(matchRoute(""), { name: "home" });
  assert.deepEqual(matchRoute("/article"), { name: "list", type: "article" });
  assert.deepEqual(matchRoute("/article/"), { name: "list", type: "article" });
  assert.deepEqual(matchRoute("/article/new"), { name: "new", type: "article" });
  assert.deepEqual(matchRoute("/article/abc%20d"), { name: "edit", type: "article", id: "abc d" });
  assert.deepEqual(matchRoute("/a/b/c"), { name: "notFound", path: "/a/b/c" });
  assert.deepEqual(matchRoute("/a/%E0%A4%A"), { name: "notFound", path: "/a/%E0%A4%A" }, "a malformed escape");
});

test("routePath round-trips through matchRoute", () => {
  const routes: Route[] = [
    { name: "home" }, { name: "list", type: "page" }, { name: "new", type: "page" },
    { name: "edit", type: "page", id: "x/y z" },
  ];
  for (const r of routes) assert.deepEqual(matchRoute(routePath(r)), r);
});

test("a host's row joins the table", () => {
  const table = [{ pattern: "/settings", route: () => ({ name: "notFound", path: "settings-screen" }) as Route }, ...routeTable];
  assert.deepEqual(matchRoute("/settings", table), { name: "notFound", path: "settings-screen" });
});

test("base paths normalize and join", () => {
  assert.equal(normalizeBase("/admin/"), "/admin");
  assert.equal(normalizeBase("studio"), "/studio");
  assert.equal(normalizeBase("/"), "");
  assert.equal(absolutePath("/studio", "/article/new"), "/studio/article/new");
  assert.equal(absolutePath("/", "/article"), "/article");
});

test("appPath keeps in-app paths and leaves the server's routes alone", () => {
  assert.equal(appPath("/studio", "/studio"), "/");
  assert.equal(appPath("/studio", "/studio/"), "/");
  assert.equal(appPath("/studio", "/studio/page/1"), "/page/1");
  assert.equal(appPath("/studio", "/studios"), null);
  assert.equal(appPath("/studio", "/blog"), null);
  assert.equal(appPath("/studio", "/studio/api/schema"), null);
  assert.equal(appPath("/studio", "/studio/preview/1"), null);
  assert.equal(appPath("/studio", "/studio/apiary"), "/apiary");
});
