import { test } from "node:test";
import assert from "node:assert/strict";
import { absolutePath, appPath, listFilters, listSearch, matchRoute, mediaQuery, mediaSearch, normalizeBase, routePath, routeTable, type Route } from "./routes.ts";

test("matchRoute maps every route and falls back to Not found", () => {
  assert.deepEqual(matchRoute("/"), { name: "home" });
  assert.deepEqual(matchRoute(""), { name: "home" });
  assert.deepEqual(matchRoute("/content/article"), { name: "list", type: "article" });
  assert.deepEqual(matchRoute("/content/article/"), { name: "list", type: "article" });
  assert.deepEqual(matchRoute("/content/article/new"), { name: "new", type: "article" });
  assert.deepEqual(matchRoute("/content/article/abc%20d"), { name: "edit", type: "article", id: "abc d" });
  assert.deepEqual(matchRoute("/settings/site"), { name: "settings", type: "site" });
  assert.deepEqual(matchRoute("/media"), { name: "media" });
  assert.deepEqual(matchRoute("/tags"), { name: "tags" });
  assert.deepEqual(matchRoute("/menus"), { name: "menus" });
  assert.deepEqual(matchRoute("/menus/m1"), { name: "menu", id: "m1" });
  assert.deepEqual(matchRoute("/inquiries"), { name: "inquiries" });
  assert.deepEqual(matchRoute("/inquiries/i1"), { name: "inquiry", id: "i1" });
  assert.deepEqual(matchRoute("/plugins/seo"), { name: "plugin", plugin: "seo", path: "" });
  assert.deepEqual(matchRoute("/plugins/seo/rules/r%201"), { name: "plugin", plugin: "seo", path: "rules/r%201" });
  assert.deepEqual(matchRoute("/content"), { name: "notFound", path: "/content" });
  assert.deepEqual(matchRoute("/settings"), { name: "notFound", path: "/settings" });
  assert.deepEqual(matchRoute("/plugins"), { name: "notFound", path: "/plugins" });
  assert.deepEqual(matchRoute("/content/a/b/c"), { name: "notFound", path: "/content/a/b/c" });
  assert.deepEqual(matchRoute("/content/a/%E0%A4%A"), { name: "notFound", path: "/content/a/%E0%A4%A" }, "a malformed escape");
});

test("the old /{type} paths fall to Not found, with no redirect", () => {
  for (const path of ["/article", "/article/new", "/article/abc"]) {
    assert.deepEqual(matchRoute(path), { name: "notFound", path });
  }
});

test("a type slug never collides with a fixed screen", () => {
  for (const slug of ["media", "tags", "menus", "inquiries", "settings", "plugins", "api", "preview", "new"]) {
    assert.deepEqual(matchRoute(routePath({ name: "list", type: slug })), { name: "list", type: slug });
    assert.deepEqual(matchRoute(routePath({ name: "settings", type: slug })), { name: "settings", type: slug });
    assert.equal(appPath("/studio", absolutePath("/studio", routePath({ name: "list", type: slug }))), `/content/${slug}`);
  }
});

test("routePath round-trips through matchRoute", () => {
  const routes: Route[] = [
    { name: "home" }, { name: "list", type: "page" }, { name: "new", type: "page" },
    { name: "edit", type: "page", id: "x/y z" }, { name: "settings", type: "site settings" },
    { name: "media" }, { name: "tags" }, { name: "menus" }, { name: "menu", id: "a/b" },
    { name: "inquiries" }, { name: "inquiry", id: "q 1" },
    { name: "plugin", plugin: "seo", path: "" }, { name: "plugin", plugin: "s e o", path: "rules/r%201" },
  ];
  for (const r of routes) assert.deepEqual(matchRoute(routePath(r)), r);
});

test("every row of the table is reached by its own pattern", () => {
  const names = new Set(routeTable.map((row) => matchRoute(row.pattern.replace(/:[a-z]+/g, "x").replace("/*", "")).name));
  assert.equal(names.size, routeTable.length);
  assert.ok(!names.has("notFound"));
});

test("list filters read from and write to the query", () => {
  const orders = ["created_at:desc", "created_at:asc"];
  assert.deepEqual(listFilters("", orders), { q: "", status: "", order: "created_at:desc" });
  assert.deepEqual(listFilters("?q=+hello+&status=draft&order=created_at:asc", orders), { q: "hello", status: "draft", order: "created_at:asc" });
  assert.deepEqual(listFilters("?status=archived&order=title", orders), { q: "", status: "", order: "created_at:desc" }, "unknown values fall back");
  assert.equal(listSearch({ q: "", status: "", order: "created_at:desc" }, orders), "");
  assert.equal(listSearch({ q: "a b&c", status: "published", order: "created_at:asc" }, orders), "?q=a+b%26c&status=published&order=created_at%3Aasc");
  const f = { q: "x/y", status: "draft", order: "created_at:asc" } as const;
  assert.deepEqual(listFilters(listSearch(f, orders), orders), f);
  assert.deepEqual(listFilters("?status=pending&q=x&order=created_at:asc", orders), { q: "", status: "pending", order: "created_at:desc" }, "pending takes no search or order");
  assert.equal(listSearch({ q: "x", status: "pending", order: "created_at:asc" }, orders), "?status=pending");
});

test("a host's row joins the table", () => {
  const table = [{ pattern: "/settings", route: () => ({ name: "notFound", path: "settings-screen" }) as Route }, ...routeTable];
  assert.deepEqual(matchRoute("/settings", table), { name: "notFound", path: "settings-screen" });
});

test("base paths normalize and join", () => {
  assert.equal(normalizeBase("/admin/"), "/admin");
  assert.equal(normalizeBase("studio"), "/studio");
  assert.equal(normalizeBase("/"), "");
  assert.equal(absolutePath("/studio", "/content/article/new"), "/studio/content/article/new");
  assert.equal(absolutePath("/", "/content/article"), "/content/article");
});

test("appPath keeps in-app paths and leaves the server's routes alone", () => {
  assert.equal(appPath("/studio", "/studio"), "/");
  assert.equal(appPath("/studio", "/studio/"), "/");
  assert.equal(appPath("/studio", "/studio/content/page/1"), "/content/page/1");
  assert.equal(appPath("/studio", "/studios"), null);
  assert.equal(appPath("/studio", "/blog"), null);
  assert.equal(appPath("/studio", "/studio/api/schema"), null);
  assert.equal(appPath("/studio", "/studio/preview/1"), null);
  assert.equal(appPath("/studio", "/studio/apiary"), "/apiary");
});

test("the media library's filename search lives in q", () => {
  assert.equal(mediaQuery(""), "");
  assert.equal(mediaQuery("?q=+logo+png+"), "logo png");
  assert.equal(mediaQuery("?other=1"), "");
  assert.equal(mediaSearch(""), "");
  assert.equal(mediaSearch("  "), "");
  assert.equal(mediaSearch(" logo & co "), "?q=logo+%26+co");
  assert.equal(mediaQuery(mediaSearch("100% a_b")), "100% a_b");
});
