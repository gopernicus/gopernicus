import { expect, test, type Locator, type Page } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";

const API = "/studio/api";
const JSON_HEADERS = { "Content-Type": "application/json" };

/** A run-unique suffix, so the three engines share one database without clashing. */
const unique = (info: { project: { name: string } }) => `${info.project.name} ${Date.now()}`;

/** Loads an admin URL and checks the document carries the admin's CSP. */
async function open(page: Page, path: string) {
  const res = await page.goto("/studio" + path);
  expect(res?.headers()["content-security-policy"]).toContain("script-src 'self'");
}

async function expectAxeClean(page: Page) {
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`)).toEqual([]);
}

async function expectNoCspViolations(page: Page) {
  expect(await page.evaluate(() => window.cspViolations)).toEqual([]);
}

const heading = (page: Page, name: string | RegExp) => page.getByRole("heading", { level: 1, name });
const row = (page: Page, name: string) => page.getByRole("list", { name: "Tags" }).getByRole("listitem").filter({ hasText: name });

/** The slug the admin's titleSlug (and sdk.Slugify) makes of a run-unique name. */
const slugOf = (name: string) => name.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "");

test("tags: create, rename, edit the slug, delete; the public archive follows the slug", async ({ page }, info) => {
  const run = unique(info);
  const name = `Topic ${run}`;

  await open(page, "/");
  await page.getByRole("navigation", { name: "Admin" }).getByRole("link", { name: "Tags" }).click();
  await expect(heading(page, "Tags")).toBeFocused();
  await expect(page).toHaveURL(/\/studio\/tags$/);
  await expect(page.getByRole("link", { name: "Tags" })).toHaveAttribute("aria-current", "page");

  // A blank name is refused in place.
  await page.getByRole("button", { name: "Add tag" }).click();
  await expect(page.getByLabel("New tag")).toBeFocused();
  await expect(page.getByText("Enter a tag name.")).toBeVisible();

  // Create.
  await page.getByLabel("New tag").fill(name);
  await page.getByRole("button", { name: "Add tag" }).click();
  await expect(row(page, name)).toContainText(slugOf(name));
  await expect(page.getByLabel("New tag")).toHaveValue("");
  await expect(page.getByLabel("New tag")).toBeFocused();
  await expectAxeClean(page);

  // The same slug again is a conflict, said in place.
  await page.getByLabel("New tag").fill(name);
  await page.getByRole("button", { name: "Add tag" }).click();
  await expect(page.getByText("Another tag already uses that slug.")).toBeVisible();
  await page.getByLabel("New tag").fill("");

  // Tag a published article, so the archive has something to list.
  const article = await page.request.post(API + "/entries", { data: { type: "article", title: `Tagged ${run}`, status: "published" }, headers: JSON_HEADERS });
  expect(article.ok()).toBe(true);
  const a = (await article.json()) as { id: string };
  const tags = (await (await page.request.get(API + "/terms")).json()) as { items: { id: string; name: string }[] };
  const tagId = tags.items.find((t) => t.name === name)!.id;
  expect((await page.request.put(`${API}/entries/${a.id}`, { data: { type: "article", title: `Tagged ${run}`, status: "published", term_ids: [tagId] }, headers: JSON_HEADERS })).ok()).toBe(true);

  // Rename: the slug stays.
  const renamed = `Renamed ${run}`;
  await row(page, name).getByRole("button", { name: `Edit ${name}` }).click();
  const edit = page.getByRole("form", { name: `Edit ${name}` });
  await expect(edit.getByLabel("Name")).toBeFocused();
  await expect(edit.getByText("Changing it moves the tag's page to a new URL")).toBeVisible();
  await expectAxeClean(page);
  await edit.getByLabel("Name").fill(renamed);
  await edit.getByRole("button", { name: "Save tag" }).click();
  await expect(row(page, renamed).getByRole("button", { name: `Edit ${renamed}` })).toBeFocused();
  await expect(row(page, renamed)).toContainText(slugOf(name));

  // Edit the slug: the archive moves.
  const moved = `moved-${slugOf(run)}`;
  await row(page, renamed).getByRole("button", { name: `Edit ${renamed}` }).click();
  await page.getByRole("form", { name: `Edit ${renamed}` }).getByLabel("Slug").fill(moved);
  await page.getByRole("form", { name: `Edit ${renamed}` }).getByRole("button", { name: "Save tag" }).click();
  await expect(row(page, renamed)).toContainText(moved);
  expect((await page.request.get(`/tag/${slugOf(name)}`)).status()).toBe(404);
  const archive = await page.request.get(`/tag/${moved}`);
  expect(archive.status()).toBe(200);
  expect(await archive.text()).toContain(`Tagged ${run}`);

  // Escape cancels an edit.
  await row(page, renamed).getByRole("button", { name: `Edit ${renamed}` }).click();
  await page.keyboard.press("Escape");
  await expect(row(page, renamed).getByRole("button", { name: `Edit ${renamed}` })).toBeFocused();

  // Delete, behind the confirmation; Cancel keeps it.
  await row(page, renamed).getByRole("button", { name: `Delete ${renamed}` }).click();
  const confirm = page.getByRole("dialog", { name: `Delete the tag “${renamed}”?` });
  await expect(confirm.getByRole("button", { name: "Cancel" })).toBeFocused();
  await expectAxeClean(page);
  await confirm.getByRole("button", { name: "Cancel" }).click();
  await expect(row(page, renamed)).toHaveCount(1);
  await row(page, renamed).getByRole("button", { name: `Delete ${renamed}` }).click();
  await confirm.getByRole("button", { name: "Delete tag" }).click();
  await expect(row(page, renamed)).toHaveCount(0);
  await expect(heading(page, "Tags")).toBeFocused();
  expect((await page.request.get(`/tag/${moved}`)).status()).toBe(404);
  const stored = (await (await page.request.get(`${API}/entries/${a.id}`)).json()) as { term_ids: string[] };
  expect(stored.term_ids).toEqual([]);
  await expectNoCspViolations(page);
});

test("the editor's Add tag creates a tag in place and ticks it; an existing name ticks that tag", async ({ page }, info) => {
  const run = unique(info);
  const created = await page.request.post(API + "/entries", { data: { type: "article", title: `Editor tags ${run}`, status: "draft" }, headers: JSON_HEADERS });
  const e = (await created.json()) as { id: string };
  const existing = `Existing ${run}`;
  expect((await page.request.post(API + "/terms", { data: { name: existing }, headers: JSON_HEADERS })).ok()).toBe(true);

  await open(page, `/content/article/${e.id}`);
  await expect(heading(page, `Editor tags ${run}`)).toBeVisible();
  const box = page.getByRole("group", { name: "Tags" });
  // No Categories box any more.
  await expect(page.getByRole("group", { name: "Categories" })).toHaveCount(0);

  // Enter in the box adds the tag; it does not submit the editor.
  const fresh = `Fresh ${run}`;
  await box.getByLabel("New tag").fill(fresh);
  await box.getByLabel("New tag").press("Enter");
  await expect(box.getByLabel(fresh)).toBeChecked();
  await expect(box.getByLabel("New tag")).toHaveValue("");

  // An existing tag's name, in another case, ticks it instead of making a second.
  await box.getByLabel("New tag").fill(existing.toUpperCase());
  await box.getByRole("button", { name: "Add tag" }).click();
  await expect(box.getByLabel(existing)).toBeChecked();
  await expect(box.getByRole("checkbox", { name: existing })).toHaveCount(1);
  await expectAxeClean(page);

  await expect(page.getByTestId("editor-state")).toHaveText(/^(Draft saved|Saved) \d/);
  const draft = (await (await page.request.get(`${API}/entries/${e.id}/draft`)).json()) as { term_ids: string[] };
  const all = (await (await page.request.get(API + "/terms")).json()) as { items: { id: string; name: string }[] };
  const ids = all.items.filter((t) => t.name === fresh || t.name === existing).map((t) => t.id);
  expect([...draft.term_ids].sort()).toEqual(ids.sort());
  expect(all.items.filter((t) => t.name.toLowerCase() === existing.toLowerCase())).toHaveLength(1);
  await expectNoCspViolations(page);
});

test("/category/x is Not found: categories are gone", async ({ page }) => {
  expect((await page.request.get("/category/x")).status()).toBe(404);
});

test("keyboard only: add, rename and delete a tag", async ({ page, browserName }, info) => {
  const tab = browserName === "webkit" ? "Alt+Tab" : "Tab";
  const tabTo = async (target: Locator, back = false) => {
    for (let i = 0; i < 60; i++) {
      if (await target.evaluate((el) => el === document.activeElement)) return;
      await page.keyboard.press(back ? `Shift+${tab}` : tab);
    }
    throw new Error(`Tab never reached ${target}`);
  };
  const name = `Keys ${unique(info)}`;

  await open(page, "/");
  await tabTo(page.getByRole("navigation", { name: "Admin" }).getByRole("link", { name: "Tags" }));
  await page.keyboard.press("Enter");
  await expect(heading(page, "Tags")).toBeFocused();
  await tabTo(page.getByLabel("New tag"));
  await page.keyboard.type(name);
  await page.keyboard.press("Enter");
  await expect(row(page, name)).toHaveCount(1);

  await tabTo(row(page, name).getByRole("button", { name: `Edit ${name}` }));
  await page.keyboard.press("Enter");
  const edit = page.getByRole("form", { name: `Edit ${name}` });
  await expect(edit.getByLabel("Name")).toBeFocused();
  await page.keyboard.press("End");
  await page.keyboard.type(" 2");
  await page.keyboard.press("Enter");
  const renamed = `${name} 2`;
  await expect(row(page, renamed).getByRole("button", { name: `Edit ${renamed}` })).toBeFocused();

  await tabTo(row(page, renamed).getByRole("button", { name: `Delete ${renamed}` }));
  await page.keyboard.press("Enter");
  const confirm = page.getByRole("dialog", { name: `Delete the tag “${renamed}”?` });
  await expect(confirm.getByRole("button", { name: "Cancel" })).toBeFocused();
  await page.keyboard.press(`Shift+${tab}`);
  await expect(confirm.getByRole("button", { name: "Delete tag" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(heading(page, "Tags")).toBeFocused();
  await expect(row(page, renamed)).toHaveCount(0);
  await expectNoCspViolations(page);
});
