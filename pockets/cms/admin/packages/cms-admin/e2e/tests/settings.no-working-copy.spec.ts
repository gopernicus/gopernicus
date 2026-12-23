import { expect, test, type Page } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";

// The settings screen on a host with no working copy: examples/cms started
// with CMS_ADMIN_NO_WORKING_COPY=1 (see playwright.config.ts). Save writes the
// settings live, first save included, and Enter in a field saves.

const API = "/studio/api";
const SETTINGS = "/settings/settings";

const unique = (info: { project: { name: string } }) => `${info.project.name} ${Date.now()}`;

async function open(page: Page, path: string) {
  const res = await page.goto("/studio" + path);
  expect(res?.headers()["content-security-policy"]).toContain("script-src 'self'");
}

async function expectAxeClean(page: Page) {
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`)).toEqual([]);
}

/** Deletes the settings entry, so the screen starts before its first save. */
async function deleteSettings(page: Page) {
  const res = await page.request.get(`${API}/singletons/settings`);
  if (res.status() === 404) return;
  const { id } = (await res.json()) as { id: string };
  expect((await page.request.delete(`${API}/entries/${id}`)).status()).toBe(204);
}

test("settings without a working copy: Save goes live, first save included, and Enter saves", async ({ page }, info) => {
  const run = unique(info);
  await deleteSettings(page);
  const schema = await (await page.request.get(`${API}/schema`)).json();
  expect(schema.capabilities.working_copy).toBe(false);

  await open(page, SETTINGS);
  const form = page.getByRole("form", { name: "Site settings" });
  await expect(page.getByText("Changes show on every page of the site once saved.")).toBeVisible();
  await expect(page.getByRole("button", { name: /^Publish/ })).toHaveCount(0);
  await expectAxeClean(page);

  // The first Save creates the entry published; focus lands on the field.
  await form.getByLabel("Tagline").fill(`One ${run}`);
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByTestId("editor-state")).toHaveText(/^Saved at /);
  await expect(form.getByLabel("Tagline")).toBeFocused();
  const first = await (await page.request.get(`${API}/singletons/settings`)).json();
  expect(first.status).toBe("published");
  const site = await page.context().newPage();
  await site.goto("/");
  await expect(site.locator(".site-footer .site-tagline")).toHaveText(`One ${run}`);

  // A second Save edits it live; no draft, no Discard.
  await form.getByLabel("Tagline").fill(`Two ${run}`);
  await expect(page.getByTestId("editor-state")).toHaveText("Unsaved changes");
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByTestId("editor-state")).toHaveText(/^Updated the site at /);
  await expect(page.getByRole("button", { name: "Discard changes" })).toHaveCount(0);
  await site.goto("/");
  await expect(site.locator(".site-footer .site-tagline")).toHaveText(`Two ${run}`);

  // Enter in the field saves too.
  await form.getByLabel("Tagline").fill(`Three ${run}`);
  await form.getByLabel("Tagline").press("Enter");
  await expect(page.getByTestId("editor-state")).toHaveText(/^Updated the site at /);
  await site.goto("/");
  await expect(site.locator(".site-footer .site-tagline")).toHaveText(`Three ${run}`);
  const last = await (await page.request.get(`${API}/singletons/settings`)).json();
  expect(last.id).toBe(first.id);
  await expectAxeClean(page);
  expect(await page.evaluate(() => window.cspViolations)).toEqual([]);
});
