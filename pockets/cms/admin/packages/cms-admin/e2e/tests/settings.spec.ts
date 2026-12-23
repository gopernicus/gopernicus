import { expect, test, type Locator, type Page } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";

// examples/cms registers a "settings" singleton (cms.Config.SettingsType) whose
// tagline its theme renders in every page's footer. The three engines share
// one database, so each test starts from a known state through the API.

const API = "/studio/api";
const JSON_HEADERS = { "Content-Type": "application/json" };
const SETTINGS = "/settings/settings";
const STALE = "The site settings changed in another tab or by another editor.";

/** A run-unique suffix, so the three engines share one database without clashing. */
const unique = (info: { project: { name: string } }) => `${info.project.name} ${Date.now()}`;

/** Loads an admin URL and checks the document carries the admin's CSP. */
async function open(page: Page, path: string) {
  const res = await page.goto("/studio" + path);
  expect(res?.headers()["content-security-policy"]).toContain("script-src 'self'");
  expect(res?.headers()["content-security-policy"]).toContain("style-src 'self'");
}

async function expectAxeClean(page: Page) {
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`)).toEqual([]);
}

async function expectNoCspViolations(page: Page) {
  expect(await page.evaluate(() => window.cspViolations)).toEqual([]);
}

const heading = (page: Page, name: string | RegExp) => page.getByRole("heading", { level: 1, name });
/** The autosave status after a draft save on a live entry. */
const DRAFT_SAVED = /^Draft saved \d/;

/** Deletes the settings entry, so the screen starts before its first Publish. */
async function deleteSettings(page: Page) {
  const res = await page.request.get(`${API}/singletons/settings`);
  if (res.status() === 404) return;
  expect(res.ok(), await res.text()).toBe(true);
  const { id } = (await res.json()) as { id: string };
  expect((await page.request.delete(`${API}/entries/${id}`)).status()).toBe(204);
}

/** Publishes the settings with tagline and no pending draft; returns the entry ID. */
async function publishSettings(page: Page, tagline: string): Promise<string> {
  await deleteSettings(page);
  const res = await page.request.put(`${API}/singletons/settings`, { data: { title: "", status: "published", fields: { tagline } }, headers: JSON_HEADERS });
  expect(res.status(), await res.text()).toBe(201);
  return ((await res.json()) as { id: string }).id;
}

/** The tagline the public home page shows in its footer. */
async function publicTagline(page: Page): Promise<Locator> {
  await page.goto("/");
  return page.locator(".site-footer .site-tagline");
}

test("settings: the first Publish creates them, later edits autosave and publish, and every page shows them", async ({ page }, info) => {
  const run = unique(info);
  await deleteSettings(page);

  // The nav's Settings group opens the screen.
  await open(page, "/");
  const nav = page.getByRole("navigation", { name: "Admin" });
  await expect(nav.getByRole("heading", { name: "Settings" })).toBeVisible();
  await nav.getByRole("link", { name: "Site settings" }).click();
  await expect(heading(page, "Site settings")).toBeFocused();
  await expect(page).toHaveURL(/\/studio\/settings\/settings$/);
  await expect(nav.getByRole("link", { name: "Site settings" })).toHaveAttribute("aria-current", "page");
  await expect(page.locator('[aria-current="page"]')).toHaveCount(1);

  // Before the first Publish: the type's fields only, no preview, and the note.
  const form = page.getByRole("form", { name: "Site settings" });
  await expect(form.getByLabel("Tagline")).toHaveValue("");
  await expect(form.getByLabel("Title")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Preview" })).toHaveCount(0);
  await expect(page.getByText("Changes show on every page of the site once published.")).toBeVisible();
  await expectAxeClean(page);

  const first = `First ${run}`;
  await form.getByLabel("Tagline").fill(first);
  await page.getByRole("button", { name: "Publish", exact: true }).click();
  await expect(page.getByTestId("editor-state")).toHaveText(/^Published at /);
  await expect(page.getByRole("button", { name: /^Publish/ })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Unpublish" })).toHaveCount(0);
  await expect(heading(page, "Site settings")).toBeVisible();
  const stored = await (await page.request.get(`${API}/singletons/settings`)).json();
  expect(stored.status).toBe("published");
  expect(stored.fields.tagline).toBe(first);
  await expect(await publicTagline(page)).toHaveText(first);

  // After it: an edit autosaves as a draft and the site keeps the live value.
  await open(page, SETTINGS);
  await expect(form.getByLabel("Tagline")).toHaveValue(first);
  await expect(page.getByTestId("editor-state")).toHaveText("Live and up to date");
  const second = `Second ${run}`;
  await form.getByLabel("Tagline").fill(second);
  await expect(page.getByTestId("editor-state")).toHaveText(DRAFT_SAVED);
  await expect(page.getByText("Draft changes are saved but not live.")).toBeVisible();
  await expectAxeClean(page);
  const other = await page.context().newPage();
  await expect(await publicTagline(other)).toHaveText(first);

  // Publish changes puts it on every page; a singleton is never unpublished.
  await page.getByRole("button", { name: "Publish changes" }).click();
  await expect(page.getByTestId("editor-state")).toHaveText(/^Published at /);
  await expect(page.getByRole("button", { name: "Publish changes" })).toHaveCount(0);
  await expect(await publicTagline(other)).toHaveText(second);
  await other.goto("/contact");
  await expect(other.locator(".site-footer .site-tagline")).toHaveText(second);
  expect((await page.request.post(`${API}/entries/${stored.id}/unpublish`)).status()).toBe(400);

  // Discard drops a draft and shows the live value again.
  await form.getByLabel("Tagline").fill(`Dropped ${run}`);
  await expect(page.getByTestId("editor-state")).toHaveText(DRAFT_SAVED);
  await page.getByRole("button", { name: "Discard changes" }).click();
  await page.getByRole("dialog", { name: "Discard the draft changes?" }).getByRole("button", { name: "Discard changes" }).click();
  await expect(page.getByTestId("editor-state")).toHaveText("Discarded the draft. The editor shows the live site settings.");
  await expect(form.getByLabel("Tagline")).toHaveValue(second);

  // With a working copy, PUT singletons is create-only once the entry exists.
  const put = await page.request.put(`${API}/singletons/settings`, { data: { title: "", fields: { tagline: "live edit" } }, headers: JSON_HEADERS });
  expect(put.status()).toBe(409);
  expect((await put.json()).code).toBe("already_exists");
  await other.close();
  await expectNoCspViolations(page);
});

test("settings: a second tab's edit raises the stale dialog, which loads the latest", async ({ page, browser }, info) => {
  const run = unique(info);
  await publishSettings(page, `Start ${run}`);
  await open(page, SETTINGS);
  const form = page.getByRole("form", { name: "Site settings" });
  await expect(form.getByLabel("Tagline")).toHaveValue(`Start ${run}`);

  // Another tab (its own browser context) edits the settings and autosaves.
  const ctx2 = await browser.newContext({ baseURL: info.project.use.baseURL ?? "" });
  const tab2 = await ctx2.newPage();
  await tab2.goto("/studio" + SETTINGS);
  await tab2.getByLabel("Tagline").fill(`From tab 2 ${run}`);
  await expect(tab2.getByTestId("editor-state")).toHaveText(DRAFT_SAVED);

  // This tab's autosave now loses: nothing is overwritten.
  await form.getByLabel("Tagline").fill(`From tab 1 ${run}`);
  const dialog = page.getByRole("dialog", { name: STALE });
  await expect(dialog).toBeVisible();
  const kept = dialog.getByRole("textbox", { name: "Tagline" });
  await expect(kept).toHaveValue(`From tab 1 ${run}`);
  await expect(kept).toBeFocused();
  await expect(page.getByTestId("editor-state")).toHaveText("Not saved: the site settings changed elsewhere.");
  await expectAxeClean(page);

  await dialog.getByRole("button", { name: "Load the latest" }).click();
  await expect(dialog).toBeHidden();
  await expect(form.getByLabel("Tagline")).toHaveValue(`From tab 2 ${run}`);
  await expect(page.getByTestId("editor-state")).toHaveText("Loaded the latest version.");
  await ctx2.close();
  await expectNoCspViolations(page);
});

test("settings: published elsewhere before this tab's first Publish, the typed values show before Load the latest", async ({ page }, info) => {
  const run = unique(info);
  await deleteSettings(page);
  await open(page, SETTINGS);
  const form = page.getByRole("form", { name: "Site settings" });
  await form.getByLabel("Tagline").fill(`Mine ${run}`);

  // Another editor creates them first.
  const put = await page.request.put(`${API}/singletons/settings`, { data: { title: "", status: "published", fields: { tagline: `Theirs ${run}` } }, headers: JSON_HEADERS });
  expect(put.status(), await put.text()).toBe(201);

  await page.getByRole("button", { name: "Publish", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "The site settings were published in another tab or by another editor." });
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole("textbox", { name: "Tagline" })).toHaveValue(`Mine ${run}`);
  await expect(dialog.getByRole("textbox", { name: "Tagline" })).toBeFocused();
  await expectAxeClean(page);
  // Escape keeps the way back in place.
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  await expect(page.locator(".gp-editor__stale")).toContainText("This tab's changes aren't being saved.");
  await page.locator(".gp-editor__stale").getByRole("button", { name: "Load the latest" }).click();
  await expect(form.getByLabel("Tagline")).toHaveValue(`Theirs ${run}`);
  await expect(page.getByTestId("editor-state")).toHaveText("Live and up to date");
  await expectNoCspViolations(page);
});

test("settings: keyboard only, edit and publish", async ({ page, browserName }, info) => {
  // macOS WebKit, like Safari by default, moves Tab only between form fields;
  // Option+Tab reaches links and buttons.
  const tab = browserName === "webkit" ? "Alt+Tab" : "Tab";
  const tabTo = async (target: Locator) => {
    for (let i = 0; i < 60; i++) {
      if (await target.evaluate((el) => el === document.activeElement)) return;
      await page.keyboard.press(tab);
    }
    throw new Error(`Tab never reached ${target}`);
  };
  const run = unique(info);
  await deleteSettings(page);

  await open(page, "/");
  await tabTo(page.getByRole("link", { name: "Site settings" }));
  await page.keyboard.press("Enter");
  await expect(heading(page, "Site settings")).toBeFocused();
  await tabTo(page.getByLabel("Tagline"));
  await page.keyboard.type(`Keys ${run}`);
  // Enter in a field never publishes; only the button does.
  await page.keyboard.press("Enter");
  await expect(page.getByLabel("Tagline")).toBeFocused();
  expect((await page.request.get(`${API}/singletons/settings`)).status()).toBe(404);
  await tabTo(page.getByRole("button", { name: "Publish", exact: true }));
  await page.keyboard.press("Enter");
  await expect(page.getByTestId("editor-state")).toHaveText(/^Published at /);
  // The create form is gone; focus lands on the first field, not the page.
  await expect(page.getByLabel("Tagline")).toBeFocused();

  // Focus moved into a filled field selects its text; ArrowRight keeps it, caret at the end.
  await page.keyboard.press(`Shift+${tab}`);
  await tabTo(page.getByLabel("Tagline"));
  await expect(page.getByLabel("Tagline")).toHaveValue(`Keys ${run}`);
  await page.keyboard.press("ArrowRight");
  await page.keyboard.type(" again");
  await expect(page.getByLabel("Tagline")).toHaveValue(`Keys ${run} again`);
  await expect(page.getByTestId("editor-state")).toHaveText(DRAFT_SAVED);
  await tabTo(page.getByRole("button", { name: "Publish changes" }));
  await page.keyboard.press("Enter");
  await expect(page.getByTestId("editor-state")).toHaveText(/^Published at /);
  await expectNoCspViolations(page);
  await expect(await publicTagline(page)).toHaveText(`Keys ${run} again`);
});
