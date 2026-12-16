import { expect, test, type Page } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";

// A 3×2 red PNG, so the server can sniff and measure a real image.
const PNG = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAMAAAACCAIAAAASFvFNAAAAEklEQVR4nGP4z8DAwMDAwMAAAB7xA/0K2L5KAAAAAElFTkSuQmCC",
  "base64",
);

/** Creates a published page through the admin API, for the relation picker. */
async function seedPage(page: Page, title: string): Promise<string> {
  const res = await page.request.post("/studio/api/entries", {
    data: { type: "page", title, status: "published" },
    headers: { "Content-Type": "application/json" },
  });
  expect(res.status(), await res.text()).toBe(201);
  return ((await res.json()) as { id: string }).id;
}

async function open(page: Page) {
  const res = await page.goto("/studio/");
  // The page runs under cms.AdminHandler's CSP; any violation fails the specs.
  expect(res?.headers()["content-security-policy"]).toContain("script-src 'self'");
  await expect(page.getByRole("heading", { name: "Showcase", level: 1 })).toBeVisible();
}

async function savedFields(page: Page): Promise<Record<string, any>> {
  return JSON.parse((await page.getByTestId("saved-json").textContent()) || "{}");
}

test("every core editor saves and the server accepts and returns it", async ({ page }, info) => {
  const pageTitle = `Related ${info.project.name} ${Date.now()}`;
  const relatedId = await seedPage(page, pageTitle);
  await open(page);
  await page.getByLabel("Title", { exact: true }).fill(`Kit ${info.project.name} ${Date.now()}`);

  // text, number, bool, date, select
  await page.getByLabel("Tagline").fill("All the kinds");
  await page.getByLabel("Rating").fill("4.5");
  await page.getByLabel("Featured").check();
  await page.getByLabel("Starts").fill("2026-12-16T09:30");
  await page.getByLabel("Tone").selectOption("bold");

  // richtext: a heading, a paragraph with bold and a link
  const intro = page.getByRole("textbox", { name: "Intro" });
  await intro.click();
  await page.getByRole("toolbar", { name: "Intro" }).getByRole("button", { name: "Heading 2" }).click();
  await page.keyboard.type("Welcome");
  await page.keyboard.press("Enter");
  await page.keyboard.type("Read the ");
  await page.getByRole("toolbar", { name: "Intro" }).getByRole("button", { name: "Bold" }).click();
  await page.keyboard.type("docs");
  for (let i = 0; i < 4; i++) await page.keyboard.press("Shift+ArrowLeft");
  await page.getByRole("toolbar", { name: "Intro" }).getByRole("button", { name: "Link", exact: true }).click();
  const linkDialog = page.getByRole("dialog", { name: "Add link" });
  await linkDialog.getByLabel("URL").fill("javascript:alert(1)");
  await expect(linkDialog.getByText(/Use a path starting with/)).toBeVisible();
  await linkDialog.getByLabel("URL").fill("/docs");
  await linkDialog.getByRole("button", { name: "Apply" }).click();
  await expect(linkDialog).toBeHidden();

  // image: upload through the media picker
  await page.getByRole("button", { name: "Choose image Hero image" }).click();
  const media = page.getByRole("dialog", { name: "Choose an image" });
  await media.getByLabel("Upload an image").setInputFiles({ name: "red.png", mimeType: "image/png", buffer: PNG });
  await expect(media).toBeHidden();
  await expect(page.getByRole("button", { name: "Change image Hero image" })).toBeVisible();

  // relation: search and pick the seeded page
  await page.getByRole("button", { name: "Choose entry Related page" }).click();
  const picker = page.getByRole("dialog", { name: "Choose an entry" });
  await picker.getByLabel("Search by title").fill(pageTitle);
  await picker.getByRole("button", { name: new RegExp(pageTitle) }).click();
  await expect(picker).toBeHidden();
  await expect(page.getByText(pageTitle)).toBeVisible();

  // link
  const cta = page.getByRole("group", { name: "Call to action" });
  await cta.getByLabel("Link text").fill("Contact us");
  await cta.getByLabel("URL").fill("/contact");
  await cta.getByLabel("Open in a new tab").check();

  // list: two FAQ items, reorder, remove one
  const faq = page.getByRole("group", { name: "FAQ", exact: true });
  await faq.getByRole("button", { name: "Add faq item" }).click();
  await faq.getByRole("group", { name: "FAQ 1", exact: true }).getByLabel("Question").fill("First?");
  await faq.getByRole("button", { name: "Add faq item" }).click();
  await faq.getByRole("group", { name: "FAQ 2", exact: true }).getByLabel("Question").fill("Second?");
  await faq.getByRole("group", { name: "FAQ 2", exact: true }).getByRole("button", { name: "Move up" }).click();
  await expect(faq.getByRole("group", { name: "FAQ 1", exact: true }).getByLabel("Question")).toHaveValue("Second?");
  await faq.getByRole("group", { name: "FAQ 2", exact: true }).getByRole("button", { name: "Remove" }).click();
  await page.getByRole("dialog", { name: /Remove faq item 2/ }).getByRole("button", { name: "Remove" }).click();
  await expect(faq.getByRole("group", { name: /^FAQ \d$/ })).toHaveCount(1);

  // blocks: a section holding a callout, then a top-level callout moved first
  const layout = page.getByRole("group", { name: "Layout", exact: true });
  await layout.getByRole("button", { name: "Add block to layout" }).click();
  await page.getByRole("dialog", { name: "Add a block to layout" }).getByRole("button", { name: /^Section/ }).click();
  await layout.getByLabel("Heading").fill("Section heading");
  await layout.getByRole("button", { name: "Add Callout block" }).click();
  await expect(layout.getByLabel("Title")).toHaveCount(1);
  await layout.getByRole("group", { name: "Content" }).getByLabel("Title").fill("Nested callout");
  await layout.getByRole("button", { name: "Add block to layout" }).click();
  await page.getByRole("dialog", { name: "Add a block to layout" }).getByRole("button", { name: /^Callout/ }).click();
  await expect(layout.getByLabel("Title")).toHaveCount(2);
  await layout.getByLabel("Title").last().fill("Top callout");
  await layout.getByRole("group", { name: "Callout block 2 actions" }).getByRole("button", { name: "Move up" }).click();
  await layout.getByRole("group", { name: "Callout block 1 actions" }).first().getByRole("button", { name: "Duplicate" }).click();
  await layout.getByRole("group", { name: "Callout block 2 actions" }).getByRole("button", { name: "Remove" }).click();
  await page.getByRole("dialog", { name: /Remove the Callout block/ }).getByRole("button", { name: "Remove block" }).click();

  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByTestId("save-status")).toHaveText(/^Saved /);
  await page.getByRole("button", { name: "Reload from server" }).click();
  await expect(page.getByTestId("save-status")).toHaveText(/^Reloaded /);

  const f = await savedFields(page);
  expect(f.tagline).toBe("All the kinds");
  expect(f.rating).toBe(4.5);
  expect(f.featured).toBe(true);
  expect(new Date(f.starts).getTime()).toBe(new Date("2026-12-16T09:30").getTime());
  expect(f.tone).toBe("bold");
  expect(f.related).toBe(relatedId);
  expect(typeof f.hero).toBe("string");
  expect(f.cta).toEqual({ href: "/contact", label: "Contact us", newTab: true });
  expect(f.faq).toHaveLength(1);
  expect(f.faq[0].data.question).toBe("Second?");
  expect(f.intro.type).toBe("doc");
  expect(f.intro.content[0]).toMatchObject({ type: "heading", attrs: { level: 2 } });
  const marks = JSON.stringify(f.intro);
  expect(marks).toContain('"bold"');
  expect(marks).toContain('"href":"/docs"');
  expect(f.layout.map((b: any) => b.type)).toEqual(["callout", "section"]);
  expect(f.layout[0].data.title).toBe("Top callout");
  expect(f.layout[1].data.content[0].data.title).toBe("Nested callout");

  // The reloaded form shows the stored values.
  await expect(page.getByLabel("Tagline")).toHaveValue("All the kinds");
  await expect(page.getByRole("textbox", { name: "Intro" }).getByRole("heading", { name: "Welcome" })).toBeVisible();
  expect(await page.evaluate(() => window.cspViolations)).toEqual([]);
});

test("keyboard: add, move and remove blocks without a pointer", async ({ page, browserName }) => {
  // macOS WebKit, like Safari by default, moves Tab only between form fields;
  // Option+Tab reaches buttons.
  const tab = browserName === "webkit" ? "Alt+Tab" : "Tab";
  await open(page);
  const layout = page.getByRole("group", { name: "Layout", exact: true });
  const add = layout.getByRole("button", { name: "Add block to layout" });
  for (const name of ["Callout", "Section"]) {
    await add.focus();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog", { name: "Add a block to layout" });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole("button", { name: /^Callout/ })).toBeFocused();
    if (name === "Section") await page.keyboard.press(tab);
    await page.keyboard.press("Enter");
    await expect(dialog).toBeHidden();
  }
  // Esc closes the add dialog and returns focus to its button.
  await add.focus();
  await page.keyboard.press("Enter");
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog", { name: "Add a block to layout" })).toBeHidden();
  await expect(add).toBeFocused();

  // Moving keeps focus on a move button and announces the move once.
  const down = layout.getByRole("group", { name: "Callout block 1 actions" }).getByRole("button", { name: "Move down" });
  await down.focus();
  await page.keyboard.press("Enter");
  await expect(page.locator('p[role="status"]')).toHaveText("Callout moved to position 2 of 2.");
  await expect(page.locator(":focus")).toHaveAttribute("data-gp-move", /:up$/);
  await expect(layout.locator("summary").first()).toContainText("Section");

  // Remove with the keyboard: Cancel has focus first (the safe choice).
  const remove = layout.getByRole("group", { name: "Callout block 2 actions" }).getByRole("button", { name: "Remove" });
  await remove.focus();
  await page.keyboard.press("Enter");
  const confirm = page.getByRole("dialog", { name: /Remove the Callout block/ });
  await expect(confirm.getByRole("button", { name: "Cancel" })).toBeFocused();
  await page.keyboard.press(`Shift+${tab}`);
  await page.keyboard.press("Enter");
  await expect(confirm).toBeHidden();
  await expect(layout.locator("summary")).toHaveCount(1);
  await expect(add).toBeFocused();
});

test("no axe violations with every editor on the page", async ({ page }) => {
  await open(page);
  const layout = page.getByRole("group", { name: "Layout", exact: true });
  await layout.getByRole("button", { name: "Add block to layout" }).click();
  await page.getByRole("dialog", { name: "Add a block to layout" }).getByRole("button", { name: /^Section/ }).click();
  await layout.getByRole("button", { name: "Add Callout block" }).click();
  await page.getByRole("group", { name: "FAQ", exact: true }).getByRole("button", { name: "Add faq item" }).click();
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`)).toEqual([]);
  expect(await page.evaluate(() => window.cspViolations)).toEqual([]);
});
