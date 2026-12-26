import { expect, test, type Locator, type Page } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";

// A 3×2 red PNG, so the server can sniff and measure a real image.
const PNG = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAMAAAACCAIAAAASFvFNAAAAEklEQVR4nGP4z8DAwMDAwMAAAB7xA/0K2L5KAAAAAElFTkSuQmCC",
  "base64",
);
const API = "/studio/api";
const JSON_HEADERS = { "Content-Type": "application/json" };

/** A run-unique suffix, so the three engines share one database without clashing. */
const unique = (info: { project: { name: string } }) => `${info.project.name} ${Date.now()}`;

async function apiPost<T>(page: Page, path: string, data: unknown): Promise<T> {
  const res = await page.request.post(API + path, { data, headers: JSON_HEADERS });
  expect(res.ok(), await res.text()).toBe(true);
  return (await res.json()) as T;
}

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
/** The autosave status after a save: "Saved 10:42 AM", or "Draft saved 10:42 AM" on a live entry. */
const SAVED = /^(Draft saved|Saved) \d/;

/** Counts the PUTs to an entry's draft that reach the network. */
function countDraftPuts(page: Page, entryId: string): { readonly n: number } {
  const c = { n: 0 };
  page.on("request", (r) => { if (r.method() === "PUT" && r.url().endsWith(`${API}/entries/${entryId}/draft`)) c.n++; });
  return c;
}

test("list, create, edit every kind, save, publish, field error, delete", async ({ page }, info) => {
  const run = unique(info);
  const related = await apiPost<{ id: string }>(page, "/entries", { type: "page", title: `Related ${run}`, status: "published" });
  await apiPost<{ id: string }>(page, "/terms", { name: `Topics ${run}` });
  const news = await apiPost<{ id: string }>(page, "/terms", { name: `News ${run}` });
  const tag = await apiPost<{ id: string }>(page, "/terms", { name: `Tagged ${run}` });

  // Home → list.
  await open(page, "/");
  await expect(heading(page, "Content")).toBeVisible();
  await expect(page).toHaveTitle("Content · Acme admin");
  await expectAxeClean(page);
  await page.getByRole("navigation", { name: "Admin" }).getByRole("link", { name: "Showcases" }).click();
  await expect(heading(page, "Showcases")).toBeFocused();
  await expect(page.getByRole("link", { name: "Showcases" })).toHaveAttribute("aria-current", "page");
  await expect(page.locator('[aria-current="page"]')).toHaveCount(1);
  await expectAxeClean(page);

  // Create from a title alone.
  await page.getByRole("link", { name: "New showcase" }).click();
  await expect(heading(page, "New showcase")).toBeVisible();
  await expectAxeClean(page);
  const title = `Showcase ${run}`;
  await page.getByLabel("Title").fill(title);
  await page.getByRole("button", { name: "Create showcase" }).click();
  await expect(heading(page, title)).toBeVisible();
  await expect(page).toHaveURL(/\/studio\/content\/showcase\/[^/]+$/);
  const editorUrl = page.url();
  await expectAxeClean(page);

  // The spine.
  const body = page.locator("#gp-entry-body");
  await body.click();
  await page.keyboard.type("The body text.");
  await page.locator("#gp-entry-excerpt").fill("A short summary.");
  await page.getByLabel("Template").selectOption("wide");
  // Tags: two of three.
  await page.getByRole("group", { name: "Tags" }).getByLabel(`News ${run}`).check();
  await page.getByRole("group", { name: "Tags" }).getByLabel(`Tagged ${run}`).check();

  // text, number, bool, date, select
  await page.getByLabel("Tagline").fill("All the kinds");
  await page.getByLabel("Rating").fill("4.5");
  await page.getByLabel("Featured").check();
  await page.getByLabel("Starts").fill("2026-12-16T09:30");
  await page.getByLabel("Tone").selectOption("bold");

  // richtext: a heading and a paragraph
  await page.getByRole("textbox", { name: "Intro" }).click();
  await page.getByRole("toolbar", { name: "Intro" }).getByRole("button", { name: "Heading 2" }).click();
  await page.keyboard.type("Welcome");
  await page.keyboard.press("Enter");
  await page.keyboard.type("Read on.");

  // image: upload with alt text through the media picker
  await page.getByRole("button", { name: "Choose image Hero image" }).click();
  const media = page.getByRole("dialog", { name: "Choose an image" });
  await media.getByLabel("Alt text for the upload").fill("A red square");
  await media.getByLabel("Upload an image").setInputFiles({ name: "red.png", mimeType: "image/png", buffer: PNG });
  await expect(media).toBeHidden();
  await expect(page.getByRole("img", { name: "A red square" })).toBeVisible();

  // relation
  await page.getByRole("button", { name: "Choose entry Related page" }).click();
  const picker = page.getByRole("dialog", { name: "Choose an entry" });
  await picker.getByLabel("Search by title").fill(`Related ${run}`);
  await picker.getByRole("button", { name: new RegExp(`Related ${run}`) }).click();
  await expect(picker).toBeHidden();

  // link
  const cta = page.getByRole("group", { name: "Call to action" });
  await cta.getByLabel("Link text").fill("Contact us");
  await cta.getByLabel("URL").fill("/contact");

  // list
  const faq = page.getByRole("group", { name: "FAQ", exact: true });
  await faq.getByRole("button", { name: "Add faq item" }).click();
  await faq.getByRole("group", { name: "FAQ 1", exact: true }).getByLabel("Question").fill("First?");

  // blocks: a section holding a callout
  const layout = page.getByRole("group", { name: "Layout", exact: true });
  await layout.getByRole("button", { name: "Add block to layout" }).click();
  await page.getByRole("dialog", { name: "Add a block to layout" }).getByRole("button", { name: /^Section/ }).click();
  await layout.getByLabel("Heading").fill("Section heading");
  await layout.getByRole("button", { name: "Add Callout block" }).click();
  await layout.getByRole("group", { name: "Content" }).getByLabel("Title").fill("Nested callout");

  // Autosave writes the working copy; there is no Save button.
  await expect(page.getByRole("button", { name: "Save", exact: true })).toHaveCount(0);
  await expect(page.getByTestId("editor-state")).toHaveText(SAVED);

  // A reload shows the saved working copy.
  await page.reload();
  await expect(heading(page, title)).toBeVisible();
  await expect(page.getByLabel("Tagline")).toHaveValue("All the kinds");
  await expect(page.getByLabel("Rating")).toHaveValue("4.5");
  await expect(page.getByLabel("Featured")).toBeChecked();
  await expect(page.getByLabel("Tone")).toHaveValue("bold");
  await expect(page.getByLabel("Template")).toHaveValue("wide");
  await expect(page.locator("#gp-entry-excerpt")).toHaveValue("A short summary.");
  await expect(body).toContainText("The body text.");
  await expect(page.getByRole("textbox", { name: "Intro" }).getByRole("heading", { name: "Welcome" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Change image Hero image" })).toBeVisible();
  await expect(page.getByText(`Related ${run}`)).toBeVisible();
  await expect(cta.getByLabel("URL")).toHaveValue("/contact");
  await expect(faq.getByRole("group", { name: "FAQ 1", exact: true }).getByLabel("Question")).toHaveValue("First?");
  await expect(layout.getByLabel("Heading")).toHaveValue("Section heading");
  await expect(layout.getByRole("group", { name: "Content" }).getByLabel("Title")).toHaveValue("Nested callout");
  await expect(page.getByRole("group", { name: "Tags" }).getByLabel(`News ${run}`)).toBeChecked();
  await expect(page.getByRole("group", { name: "Tags" }).getByLabel(`Topics ${run}`)).not.toBeChecked();
  await expect(page.getByRole("group", { name: "Tags" }).getByLabel(`Tagged ${run}`)).toBeChecked();
  // Never published: the draft is the whole entry, so there is no "not live" note.
  await expect(page.getByText("Draft changes are saved but not live.")).toHaveCount(0);
  await expect(page.getByTestId("editor-state")).toHaveText("Changes save automatically as a draft.");

  // Publish, then the public page shows it.
  const slug = await page.locator("#gp-entry-slug").inputValue();
  await page.getByRole("button", { name: "Publish", exact: true }).click();
  await expect(page.getByTestId("editor-state")).toHaveText(/^Published at /);
  await expect(page.locator(".gp-editor__status .gp-admin__status")).toHaveText("Published");
  const id = editorUrl.split("/").pop()!;
  const stored = await (await page.request.get(`${API}/entries/${id}`)).json();
  expect(stored.status).toBe("published");
  expect(stored.has_draft).toBe(false);
  expect(stored.template).toBe("wide");
  expect([...stored.term_ids].sort()).toEqual([news.id, tag.id].sort());
  expect(stored.fields.related).toBe(related.id);
  expect(stored.fields.rating).toBe(4.5);
  const asset = await (await page.request.get(`${API}/media/${stored.fields.hero}`)).json();
  expect(asset.alt).toBe("A red square");

  await page.goto(`/showcase/${slug}`);
  await expect(page.getByRole("heading", { level: 1, name: title })).toBeVisible();
  await expect(page.getByText("The body text.")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Section heading" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Nested callout" })).toBeVisible();

  // A server-side field error lands on its editor: an empty required question
  // inside a new FAQ item, refused at publish.
  await open(page, `/content/showcase/${id}`);
  await expect(heading(page, title)).toBeVisible();
  await faq.getByRole("button", { name: "Add faq item" }).click();
  await page.getByRole("button", { name: "Publish", exact: true }).click();
  const question = faq.getByRole("group", { name: "FAQ 2", exact: true }).getByLabel("Question");
  await expect(question).toHaveAttribute("aria-invalid", "true");
  await expect(question).toBeFocused();
  const describedBy = (await question.getAttribute("aria-describedby")) ?? "";
  expect(describedBy).not.toBe("");
  await expect(page.locator(`[id="${describedBy.split(" ").pop()}"]`)).toHaveText("Question is required.");
  // The lenient draft save went through before publish refused.
  await expect(page.getByTestId("editor-state")).toHaveText("Saved as a draft, but couldn't publish: fix the highlighted field.");
  await expect(page.getByText("Draft changes are saved but not live.")).toBeVisible();
  await expect(page.getByRole("button", { name: "Publish changes", exact: true })).toBeVisible();
  await expectAxeClean(page);
  // Typing in the field clears its error.
  await question.fill("Second?");
  await expect(question).toHaveAttribute("aria-invalid", "false");

  // Delete behind a confirmation.
  await page.getByRole("button", { name: "Delete showcase" }).click();
  const confirm = page.getByRole("dialog", { name: `Delete “${title}”?` });
  await expect(confirm.getByRole("button", { name: "Cancel" })).toBeFocused();
  await confirm.getByRole("button", { name: "Delete showcase" }).click();
  await expect(heading(page, "Showcases")).toBeVisible();
  await expect(page.locator(".gp-admin__notice")).toHaveText(`Deleted “${title}”.`);
  await expect(page.getByRole("link", { name: title })).toHaveCount(0);
  expect((await page.request.get(`${API}/entries/${id}`)).status()).toBe(404);
  await expectNoCspViolations(page);
});

test("create and edit a non-Latin title without changing the ASCII slug", async ({ page }) => {
  await open(page, "/content/article/new");
  await page.getByLabel("Title").fill("العربية");
  await page.getByRole("button", { name: "Create article" }).click();
  await expect(heading(page, "العربية")).toBeVisible();
  const slug = page.locator("#gp-entry-slug");
  await expect(slug).toHaveValue(/^article(?:-\d+)?$/);
  const originalSlug = await slug.inputValue();
  await expect(page.locator("#gp-entry-slug-note")).toHaveText(`Saved as ${originalSlug}: the title does not produce an ASCII slug, so the content type was used.`);

  await page.locator("#gp-entry-title").fill("日本語");
  await expect(page.getByTestId("editor-state")).toHaveText(SAVED);
  await page.reload();
  await expect(page.locator("#gp-entry-title")).toHaveValue("日本語");
  await expect(slug).toHaveValue(originalSlug);
});

test("create moves a taken slug to a free suffix and says so; a reserved slug is refused on the field", async ({ page }, info) => {
  const title = `Taken ${unique(info)}`;
  const first = await apiPost<{ slug: string }>(page, "/entries", { type: "page", title });
  await open(page, "/content/article/new");
  // A title with no letter or digit is still refused.
  await page.getByLabel("Title").fill("🎉");
  await page.getByRole("button", { name: "Create article" }).click();
  await expect(page.getByText("Title must contain at least one letter or digit.")).toBeVisible();
  await expect(page.getByLabel("Title")).toHaveAttribute("aria-invalid", "true");
  await page.getByLabel("Title").fill(title);
  await page.getByRole("button", { name: "Create article" }).click();
  await expect(page).toHaveURL(/\/studio\/content\/article\/[^/]+$/);
  const slug = page.locator("#gp-entry-slug");
  await expect(slug).toHaveValue(`${first.slug}-2`);
  const note = page.locator("#gp-entry-slug-note");
  await expect(note).toHaveText(`Saved as ${first.slug}-2: another entry or a site route already uses the title's slug.`);
  await expect(slug).toHaveAttribute("aria-describedby", /gp-entry-slug-note/);
  await expectAxeClean(page);

  // A slug typed in is never moved: a reserved one is refused on the field.
  await slug.fill("contact");
  await expect(note).toHaveCount(0);
  await page.getByRole("button", { name: "Publish", exact: true }).click();
  await expect(slug).toHaveAttribute("aria-invalid", "true");
  await expect(page.locator("#gp-entry-slug-error")).toHaveText("Slug is reserved.");
  await expect(slug).toBeFocused();
  await expectAxeClean(page);
  await expectNoCspViolations(page);
});

test("root types share the site root; a prefixed type serves under its prefix only", async ({ page }, info) => {
  const title = `Root ${unique(info)}`;
  const post = await apiPost<{ slug: string }>(page, "/entries", { type: "post", title, status: "published" });
  const pg = await apiPost<{ slug: string }>(page, "/entries", { type: "page", title, status: "published" });
  expect(pg.slug).toBe(`${post.slug}-2`);
  for (const path of [`/${post.slug}`, `/${pg.slug}`]) {
    await page.goto(path);
    await expect(page.getByRole("heading", { level: 1, name: title })).toBeVisible();
  }
  const shown = `Shown ${unique(info)}`;
  const show = await apiPost<{ slug: string }>(page, "/entries", { type: "showcase", title: shown, status: "published" });
  await page.goto(`/showcase/${show.slug}`);
  await expect(page.getByRole("heading", { level: 1, name: shown })).toBeVisible();
  expect((await page.request.get(`/${show.slug}`)).status()).toBe(404);
  expect((await page.request.get(`/showcase/${post.slug}`)).status()).toBe(404);
});

test("list: search, status filter, order and load more", async ({ page }, info) => {
  const run = `Bulk ${unique(info)}`;
  for (let i = 0; i < 23; i++) {
    await apiPost(page, "/entries", { type: "article", title: `${run} ${String(i).padStart(2, "0")}`, status: i % 4 === 0 ? "published" : "draft" });
  }
  await open(page, "/content/article");
  await expect(heading(page, "Articles")).toBeVisible();
  // The orders are the schema's, starting on the server's default.
  await expect(page.getByLabel("Order").locator("option")).toHaveText(["Newest first", "Oldest first"]);
  await expect(page.getByLabel("Order")).toHaveValue("created_at:desc");
  // The search runs after a pause in typing; wait for its answer (the
  // unfiltered first page looks the same: these are the newest articles).
  const searched = page.waitForResponse((r) => new URL(r.url()).searchParams.get("q") === run);
  await page.getByLabel("Search titles").fill(run);
  await searched;
  const rows = page.locator("tbody tr");
  await expect(rows.first().getByRole("rowheader").getByRole("link")).toHaveText(`${run} 22`);
  await expect(rows).toHaveCount(20);
  await expect(rows.first()).toContainText(/Published|Draft/);
  await expect(rows.first().locator("time")).toHaveAttribute("datetime", /^\d{4}-\d\d-\d\dT/);
  await expectAxeClean(page);
  const more = page.getByRole("button", { name: "Load more" });
  await more.click();
  await expect(rows).toHaveCount(23);
  await expect(more).toHaveCount(0);

  await page.getByLabel("Status").selectOption("published");
  await expect(rows).toHaveCount(6);
  for (const s of await rows.locator(".gp-admin__status").allTextContents()) expect(s).toBe("Published");

  // The filters live in the URL, so Back from an entry restores the list.
  await expect(page).toHaveURL((u) => u.pathname === "/studio/content/article" && u.searchParams.get("q") === run && u.searchParams.get("status") === "published");
  await rows.first().getByRole("rowheader").getByRole("link").click();
  await expect(heading(page, `${run} 20`)).toBeVisible();
  await page.goBack();
  await expect(heading(page, "Articles")).toBeVisible();
  await expect(page.getByLabel("Search titles")).toHaveValue(run);
  await expect(page.getByLabel("Status")).toHaveValue("published");
  await expect(rows).toHaveCount(6);
  await expect(rows.first().getByRole("rowheader").getByRole("link")).toHaveText(`${run} 20`);

  await page.getByLabel("Status").selectOption("");
  await page.getByLabel("Order").selectOption("created_at:asc");
  await expect(rows.first().getByRole("rowheader").getByRole("link")).toHaveText(`${run} 00`);

  await page.getByLabel("Search titles").fill(`${run} nothing`);
  await expect(page.getByText("No articles match.")).toBeVisible();
  await expectNoCspViolations(page);
});

test("pending changes: marked rows, the working title, and the Pending changes filter", async ({ page }, info) => {
  const run = unique(info);
  const liveTitle = `Pending live ${run}`;
  const live = await apiPost<{ id: string }>(page, "/entries", { type: "article", title: liveTitle, status: "published" });
  const fresh = await apiPost<{ id: string }>(page, "/entries", { type: "article", title: `Pending placeholder ${run}` });
  const workingTitle = `Pending working ${run}`;
  const put = await page.request.put(`${API}/entries/${fresh.id}/draft`, { data: { title: workingTitle }, headers: JSON_HEADERS });
  expect(put.ok(), await put.text()).toBe(true);

  // A draft-only edit of the live entry: the list keeps its live title and marks it.
  await open(page, `/content/article/${live.id}`);
  await expect(heading(page, liveTitle)).toBeVisible();
  await page.locator("#gp-entry-title").fill(`${liveTitle} (edited)`);
  await expect(page.getByTestId("editor-state")).toHaveText(/^Draft saved \d/);
  await page.getByRole("navigation", { name: "Admin" }).getByRole("link", { name: "Articles" }).click();
  await expect(heading(page, "Articles")).toBeVisible();
  const searched = page.waitForResponse((r) => new URL(r.url()).searchParams.get("q") === run);
  await page.getByLabel("Search titles").fill(run);
  await searched;
  const rows = page.locator("tbody tr");
  const liveRow = rows.filter({ has: page.getByRole("rowheader").getByRole("link", { name: liveTitle, exact: true }) });
  await expect(liveRow).toContainText("Pending changes");
  // A never-published entry lists under its working title; search matched its live one.
  await expect(rows.getByRole("link", { name: workingTitle, exact: true })).toHaveCount(1);
  await expectAxeClean(page);

  // The filter lists drafted entries, newest draft first, without search or order.
  await page.getByLabel("Status").selectOption("pending");
  await expect(page).toHaveURL((u) => u.searchParams.get("status") === "pending" && !u.searchParams.has("q"));
  await expect(page.getByLabel("Search titles")).toHaveCount(0);
  await expect(page.getByLabel("Order")).toHaveCount(0);
  await expect(rows.first().getByRole("rowheader").getByRole("link")).toHaveText(liveTitle);
  await expect(rows.first()).toContainText("Pending changes");
  const freshRow = rows.filter({ has: page.getByRole("link", { name: workingTitle, exact: true }) });
  await expect(freshRow).toContainText("Pending changes");
  // Drafted rows show when the draft was saved, newest first.
  const times = await rows.locator("time").evaluateAll((els) => els.slice(0, 2).map((el) => Date.parse(el.getAttribute("datetime")!)));
  expect(times[0]).toBeGreaterThanOrEqual(times[1]!);
  await expect(rows.first().getByRole("cell").nth(1)).toContainText("Draft saved");
  await expectAxeClean(page);

  // The pending list pages like every list.
  const paged = await (await page.request.get(`${API}/entries?type=article&status=pending&limit=1`)).json();
  expect(paged.items).toHaveLength(1);
  expect(paged.items[0].id).toBe(live.id);
  expect(paged.has_more).toBe(true);
  const next = await (await page.request.get(`${API}/entries?type=article&status=pending&limit=1&cursor=${encodeURIComponent(paged.next_cursor)}`)).json();
  expect(next.items[0].id).toBe(fresh.id);

  // Publishing takes the entry off the filter.
  await rows.first().getByRole("rowheader").getByRole("link").click();
  await page.getByRole("button", { name: "Publish changes" }).click();
  await expect(heading(page, `${liveTitle} (edited)`)).toBeVisible();
  await page.goBack();
  await expect(page.getByLabel("Status")).toHaveValue("pending");
  await expect(freshRow).toHaveCount(1);
  await expect(rows.filter({ hasText: liveTitle })).toHaveCount(0);

  // Leaving Pending changes brings search and order back, cleared.
  await page.getByLabel("Status").selectOption("");
  await expect(page.getByLabel("Search titles")).toHaveValue("");
  await expect(page.getByLabel("Order")).toBeVisible();
  await expectNoCspViolations(page);
});

test("pending changes: an empty filter says so", async ({ page }) => {
  // Other runs share the database and leave drafts, so the answer is fixed here.
  await page.route((u) => u.pathname === `${API}/entries` && u.searchParams.get("status") === "pending",
    (route) => route.fulfill({ json: { items: [] } }));
  await open(page, "/content/page?status=pending");
  await expect(heading(page, "Pages")).toBeVisible();
  await expect(page.getByText("No pages have pending changes.")).toBeVisible();
  await expectNoCspViolations(page);
});

test("keyboard only: create, save, publish and delete an article", async ({ page, browserName }, info) => {
  // macOS WebKit, like Safari by default, moves Tab only between form fields;
  // Option+Tab reaches links and buttons.
  const tab = browserName === "webkit" ? "Alt+Tab" : "Tab";
  const tabTo = async (target: Locator, back = false) => {
    for (let i = 0; i < 60; i++) {
      if (await target.evaluate((el) => el === document.activeElement)) return;
      await page.keyboard.press(back ? `Shift+${tab}` : tab);
    }
    throw new Error(`Tab never reached ${target}`);
  };
  const title = `Keys ${unique(info)}`;

  await open(page, "/content/article");
  await expect(heading(page, "Articles")).toBeVisible();
  await tabTo(page.getByRole("link", { name: "New article" }));
  await page.keyboard.press("Enter");
  await expect(heading(page, "New article")).toBeFocused();
  await tabTo(page.getByLabel("Title"));
  await page.keyboard.type(title);
  await page.keyboard.press("Enter");
  await expect(heading(page, title)).toBeFocused();

  await tabTo(page.locator("#gp-entry-excerpt"));
  await page.keyboard.type("Typed without a mouse.");
  await expect(page.getByTestId("editor-state")).toHaveText(SAVED);
  await tabTo(page.getByRole("button", { name: "Publish", exact: true }));
  await page.keyboard.press("Enter");
  await expect(page.getByTestId("editor-state")).toHaveText(/^Published at /);

  await tabTo(page.getByRole("button", { name: "Delete article" }));
  await page.keyboard.press("Enter");
  const confirm = page.getByRole("dialog", { name: `Delete “${title}”?` });
  await expect(confirm.getByRole("button", { name: "Cancel" })).toBeFocused();
  await page.keyboard.press(`Shift+${tab}`);
  await expect(confirm.getByRole("button", { name: "Delete article" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(heading(page, "Articles")).toBeFocused();
  await expect(page.locator(".gp-admin__notice")).toHaveText(`Deleted “${title}”.`);
  await expectNoCspViolations(page);
});

test("edits autosave can't save are guarded, and unknown paths are Not found", async ({ page }, info) => {
  const guarded = `Guarded ${unique(info)}`;
  const entry = await apiPost<{ id: string }>(page, "/entries", { type: "page", title: guarded });
  // Autosave fails, so the edits are at risk and leaving asks first.
  await page.route(`**${API}/entries/${entry.id}/draft`, (route) => route.request().method() === "PUT"
    ? route.fulfill({ status: 503, contentType: "application/json", body: JSON.stringify({ message: "unavailable" }) })
    : route.fallback());
  await open(page, `/content/page/${entry.id}`);
  await expect(page.getByRole("button", { name: "Choose parent" })).toBeVisible();
  await expect(page.getByLabel("Menu order")).toHaveValue("0");
  await page.locator("#gp-entry-title").fill("Changed");
  await expect(page.getByTestId("editor-state")).toHaveText("Unsaved changes");
  await expect(page.getByTestId("editor-state")).toHaveText("Couldn't save — retrying");

  // Leaving through an in-app link tries the save once more, then asks
  // because it failed; dismissing stays. The handler is set before the click:
  // the confirm can open before the click returns, and an unanswered one
  // stalls it.
  const asked: string[] = [];
  page.once("dialog", (d) => { asked.push(d.type()); void d.dismiss(); });
  await page.getByRole("navigation", { name: "Admin" }).getByRole("link", { name: "Articles" }).click();
  await expect.poll(() => asked).toEqual(["confirm"]);
  await expect(page).toHaveURL(new RegExp(`/studio/content/page/${entry.id}$`));
  await expect(page.locator("#gp-entry-title")).toHaveValue("Changed");
  page.once("dialog", (d) => { asked.push(d.type()); void d.accept(); });
  await page.getByRole("navigation", { name: "Admin" }).getByRole("link", { name: "Articles" }).click();
  await expect.poll(() => asked).toEqual(["confirm", "confirm"]);
  await expect(heading(page, "Articles")).toBeVisible();
  // The last save on the way out failed too, and the list says so.
  await expect(page.locator(".gp-admin__notice")).toHaveText("Your last changes to “Changed” weren't saved. Open it to review.");

  // Back asks too: dismissing keeps the editor, its edits and its URL.
  await open(page, "/content/page");
  await page.getByRole("link", { name: guarded, exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`/studio/content/page/${entry.id}$`));
  await page.locator("#gp-entry-title").fill("Changed again");
  await expect(page.getByTestId("editor-state")).toHaveText("Couldn't save — retrying");
  const types: string[] = [];
  page.once("dialog", (d) => { types.push(d.type()); void d.dismiss(); });
  await page.goBack();
  await expect.poll(() => types).toEqual(["confirm"]);
  await expect(page).toHaveURL(new RegExp(`/studio/content/page/${entry.id}$`));
  await expect(page.locator("#gp-entry-title")).toHaveValue("Changed again");
  await expect(page.getByTestId("editor-state")).toHaveText("Couldn't save — retrying");
  page.once("dialog", (d) => void d.accept());
  await page.goBack();
  await expect(heading(page, "Pages")).toBeVisible();
  await expect(page).toHaveURL(/\/studio\/content\/page$/);

  await open(page, "/nothing/here/at/all");
  await expect(heading(page, "Not found")).toBeVisible();
  await expectAxeClean(page);
  // The old /{type} paths, with no redirect, and screens not built yet.
  for (const path of ["/page", `/page/${entry.id}`, "/menus", "/settings/page"]) {
    await open(page, path);
    await expect(heading(page, "Not found")).toBeVisible();
    await expect(page).toHaveURL(new RegExp(`/studio${path}$`));
  }
  await expect(page.getByRole("navigation", { name: "Admin" }).getByRole("link", { name: "Menus" })).toHaveCount(0);
  await open(page, `/content/page/no-such-entry`);
  await expect(heading(page, "Entry not found")).toBeVisible();
  await expectNoCspViolations(page);
});

test("a 401 on autosave keeps the edits, offers sign-in in a new tab, and retries", async ({ page }, info) => {
  const title = `Session ${unique(info)}`;
  const entry = await apiPost<{ id: string }>(page, "/entries", { type: "article", title });
  await open(page, `/content/article/${entry.id}`);
  await expect(heading(page, title)).toBeVisible();
  const draft = `**${API}/entries/${entry.id}/draft`;
  await page.route(draft, (route) => route.request().method() === "PUT"
    ? route.fulfill({ status: 401, contentType: "application/json", body: JSON.stringify({ message: "unauthenticated", code: "unauthenticated" }) })
    : route.fallback());

  await page.locator("#gp-entry-excerpt").fill("Kept through a lapsed session.");
  const alert = page.locator(".gp-editor__form-error");
  await expect(alert).toContainText("Your session ended. Sign in again in a new tab, then retry.");
  const signIn = alert.getByRole("link", { name: "Sign in (opens a new tab)" });
  await expect(signIn).toHaveAttribute("target", "_blank");
  await expect(signIn).toHaveAttribute("rel", "noopener");
  await expect(signIn).toHaveAttribute("href", `/login?return_to=${encodeURIComponent(`/studio/content/article/${entry.id}`)}`);
  // Still on the editor, edits intact and still guarded.
  await expect(heading(page, title)).toBeVisible();
  await expect(page.locator("#gp-entry-excerpt")).toHaveValue("Kept through a lapsed session.");
  await expect(page.getByTestId("editor-state")).toHaveText("Couldn't save — retrying");
  await expectAxeClean(page);

  // Signed in again elsewhere: a retry (backing off from 2 s) saves.
  await page.unroute(draft);
  await expect(page.getByTestId("editor-state")).toHaveText(SAVED, { timeout: 20_000 });
  await expect(alert).toHaveCount(0);
  const stored = await (await page.request.get(`${API}/entries/${entry.id}/draft`)).json();
  expect(stored.excerpt).toBe("Kept through a lapsed session.");
  await expectNoCspViolations(page);
});

test("autosave: the draft survives a reload, the preview shows it, and leaving saves", async ({ page }, info) => {
  const title = `Autosaved ${unique(info)}`;
  const entry = await apiPost<{ id: string; slug: string }>(page, "/entries", { type: "article", title, status: "published" });
  await open(page, `/content/article/${entry.id}`);
  await expect(heading(page, title)).toBeVisible();
  await expect(page.getByRole("button", { name: "Save", exact: true })).toHaveCount(0);

  // Edit, wait for the autosave, reload: the draft is there.
  const draftTitle = `${title} (draft)`;
  await expect(page.getByTestId("editor-state")).toHaveText("Live and up to date");
  await expect(page.getByRole("button", { name: /^Publish/ })).toHaveCount(0);
  await page.locator("#gp-entry-title").fill(draftTitle);
  await expect(page.getByTestId("editor-state")).toHaveText("Unsaved changes");
  await expect(page.getByTestId("editor-state")).toHaveText(/^Draft saved \d/);
  await expect(page.getByText("Draft changes are saved but not live.")).toBeVisible();
  await page.reload();
  await expect(page.locator("#gp-entry-title")).toHaveValue(draftTitle);
  await expect(page.getByRole("button", { name: "Publish changes" })).toBeVisible();
  const live = await (await page.request.get(`${API}/entries/${entry.id}`)).json();
  expect(live.title).toBe(title);
  expect(live.has_draft).toBe(true);

  // The preview shows the draft, and the next autosave once reopened.
  const previewButton = page.getByRole("button", { name: "Preview", exact: true });
  const dialog = page.getByRole("dialog", { name: "Preview" });
  const frame = page.frameLocator(".gp-preview__frame");
  await previewButton.click();
  await expect(frame.getByRole("heading", { level: 1, name: draftTitle })).toBeVisible();
  await expectAxeClean(page);
  await dialog.getByRole("button", { name: "Close" }).click();
  await expect(dialog).toBeHidden();
  const retitled = `${title} (draft 2)`;
  await page.locator("#gp-entry-title").fill(retitled);
  await expect(page.getByTestId("editor-state")).toHaveText(SAVED);
  await previewButton.click();
  await expect(frame.getByRole("heading", { level: 1, name: retitled })).toBeVisible();
  await dialog.getByRole("button", { name: "Close" }).click();
  // The public page still shows the live title.
  const pub = await page.request.get(`/articles/${entry.slug}`);
  expect(await pub.text()).toContain(title);
  expect(await pub.text()).not.toContain("(draft");

  // Leaving the screen saves a pending edit without asking.
  let asked = false;
  page.once("dialog", (d) => { asked = true; void d.dismiss(); });
  await page.locator("#gp-entry-excerpt").fill("Saved on the way out.");
  await page.getByRole("navigation", { name: "Admin" }).getByRole("link", { name: "Articles" }).click();
  await expect(heading(page, "Articles")).toBeVisible();
  expect(asked).toBe(false);
  await expect.poll(async () => (await (await page.request.get(`${API}/entries/${entry.id}/draft`)).json()).excerpt).toBe("Saved on the way out.");
  await expectNoCspViolations(page);
});

test("a save from another tab opens the stale dialog, which shows this tab's values and loads the latest", async ({ page, browser }, info) => {
  const title = `Contended ${unique(info)}`;
  const entry = await apiPost<{ id: string }>(page, "/entries", { type: "article", title, status: "published" });
  await open(page, `/content/article/${entry.id}`);
  await expect(heading(page, title)).toBeVisible();

  // Another tab (its own browser context) opens the entry and autosaves.
  const other = await browser.newContext({ baseURL: info.project.use.baseURL ?? "" });
  const tab2 = await other.newPage();
  await tab2.goto(`/studio/content/article/${entry.id}`);
  await tab2.locator("#gp-entry-title").fill(`${title} from tab 2`);
  await tab2.locator("#gp-entry-body").click();
  await tab2.keyboard.type("Body from tab 2.");
  await expect(tab2.getByTestId("editor-state")).toHaveText(SAVED);

  // This tab's autosave now loses: nothing is overwritten.
  await page.locator("#gp-entry-excerpt").fill("Written in tab 1.");
  const dialog = page.getByRole("dialog", { name: "This article changed in another tab or by another editor." });
  await expect(dialog).toBeVisible();
  const kept = dialog.getByRole("textbox", { name: "Excerpt" });
  await expect(kept).toHaveValue("Written in tab 1.");
  await expect(kept).toHaveAttribute("readonly", "");
  await expect(kept).toBeFocused();
  await expect(dialog.getByRole("button")).toHaveText(["Load the latest"]);
  await expect(page.getByTestId("editor-state")).toHaveText("Not saved: this article changed elsewhere.");
  await expectAxeClean(page);
  const stored = await (await page.request.get(`${API}/entries/${entry.id}/draft`)).json();
  expect(stored.title).toBe(`${title} from tab 2`);
  expect(stored.excerpt).toBe("");

  // Load the latest: tab 2's draft, and autosave works again on its token.
  await dialog.getByRole("button", { name: "Load the latest" }).click();
  await expect(dialog).toBeHidden();
  await expect(page.locator("#gp-entry-title")).toHaveValue(`${title} from tab 2`);
  await expect(page.locator("#gp-entry-body")).toContainText("Body from tab 2.");
  await expect(page.locator("#gp-entry-excerpt")).toHaveValue("");
  await expect(page.getByTestId("editor-state")).toHaveText("Loaded the latest version.");
  await page.locator("#gp-entry-excerpt").fill("Written in tab 1, again.");
  await expect(page.getByTestId("editor-state")).toHaveText(SAVED);
  await expect.poll(async () => (await (await page.request.get(`${API}/entries/${entry.id}/draft`)).json()).excerpt).toBe("Written in tab 1, again.");

  // Esc dismisses the dialog but the editor stays stale, with the way back in place.
  await tab2.reload();
  await tab2.locator("#gp-entry-excerpt").fill("Tab 2 again.");
  await expect(tab2.getByTestId("editor-state")).toHaveText(SAVED);
  await page.locator("#gp-entry-body").click();
  await page.keyboard.press("End");
  await page.keyboard.type(" Tab 1 body.");
  await page.locator("#gp-entry-excerpt").fill("Tab 1 loses again.");
  await expect(dialog).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  const banner = page.locator(".gp-editor__stale");
  await expect(banner).toContainText("This tab's changes aren't being saved.");
  // Publishing a stale tab would publish a draft it has not seen: it says so instead.
  const publish = page.getByRole("button", { name: "Publish changes" });
  await expect(publish).toHaveAttribute("aria-disabled", "true");
  await publish.focus();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("status").filter({ hasText: "Load the latest first." })).toHaveCount(1);
  await expect(page.getByTestId("editor-state")).toHaveText("Not saved: this article changed elsewhere.");
  await banner.getByRole("button", { name: "Show this tab's changes" }).click();
  await expect(dialog.getByRole("textbox", { name: "Excerpt" })).toHaveValue("Tab 1 loses again.");
  // A rich-text body shows as its plain text, never the document's JSON.
  await expect(dialog.getByRole("textbox", { name: "Body" })).toHaveValue(/Tab 1 body\.$/);
  await expect(dialog.getByRole("textbox", { name: "Body" })).not.toHaveValue(/"type"/);
  await dialog.getByRole("button", { name: "Load the latest" }).click();
  await expect(page.locator("#gp-entry-excerpt")).toHaveValue("Tab 2 again.");
  await other.close();
  await expectNoCspViolations(page);
});

test("Discard changes deletes the draft and shows the live entry", async ({ page }, info) => {
  const title = `Discarded ${unique(info)}`;
  const entry = await apiPost<{ id: string }>(page, "/entries", { type: "article", title, status: "published" });
  await open(page, `/content/article/${entry.id}`);
  await expect(heading(page, title)).toBeVisible();
  await expect(page.getByRole("button", { name: "Discard changes" })).toHaveCount(0);

  await page.locator("#gp-entry-title").fill(`${title} (abandoned)`);
  await page.locator("#gp-entry-body").click();
  await page.keyboard.type("Abandoned words.");
  await expect(page.getByTestId("editor-state")).toHaveText(SAVED);
  await page.getByRole("button", { name: "Discard changes" }).click();
  const confirm = page.getByRole("dialog", { name: "Discard the draft changes?" });
  await expect(confirm.getByRole("button", { name: "Cancel" })).toBeFocused();
  await expectAxeClean(page);
  await confirm.getByRole("button", { name: "Discard changes" }).click();
  await expect(confirm).toBeHidden();
  await expect(page.locator("#gp-entry-title")).toHaveValue(title);
  await expect(page.locator("#gp-entry-body")).not.toContainText("Abandoned words.");
  await expect(page.getByTestId("editor-state")).toHaveText("Discarded the draft. The editor shows the live article.");
  await expect(page.getByRole("button", { name: "Discard changes" })).toHaveCount(0);
  expect((await page.request.get(`${API}/entries/${entry.id}/draft`)).status()).toBe(404);
  const live = await (await page.request.get(`${API}/entries/${entry.id}`)).json();
  expect(live.title).toBe(title);
  expect(live.has_draft).toBe(false);

  // The token is back to zero: the next edit starts a new draft.
  await page.locator("#gp-entry-excerpt").fill("A fresh draft.");
  await expect(page.getByTestId("editor-state")).toHaveText(SAVED);
  expect((await (await page.request.get(`${API}/entries/${entry.id}/draft`)).json()).excerpt).toBe("A fresh draft.");
  await expectNoCspViolations(page);
});

test("a refused autosave is sent once, shows the field error and leaves focus where the editor types", async ({ page }, info) => {
  const title = `Refused ${unique(info)}`;
  const entry = await apiPost<{ id: string }>(page, "/entries", { type: "article", title });
  await page.route(`**${API}/entries/${entry.id}/draft`, (route) => route.request().method() === "PUT"
    ? route.fulfill({ status: 400, contentType: "application/json", body: JSON.stringify({
        message: "validation failed", code: "validation_failed", fields: [{ field: "title", message: "Title is too long." }] }) })
    : route.fallback());
  const puts = countDraftPuts(page, entry.id);
  await open(page, `/content/article/${entry.id}`);
  await expect(heading(page, title)).toBeVisible();
  await expect(page.getByTestId("editor-state")).toHaveText("Changes save automatically as a draft.");

  const excerpt = page.locator("#gp-entry-excerpt");
  await excerpt.fill("Typing here.");
  await expect(page.getByTestId("editor-state")).toHaveText("Couldn't save: fix the highlighted field.");
  await expect(page.locator("#gp-entry-title")).toHaveAttribute("aria-invalid", "true");
  await expect(excerpt).toBeFocused();
  await page.waitForTimeout(7_000);
  expect(puts.n).toBe(1);
  await expect(excerpt).toBeFocused();

  // The next edit tries again (once).
  await excerpt.press("End");
  await excerpt.pressSequentially("!");
  await expect.poll(() => puts.n).toBe(2);
  await expect(excerpt).toBeFocused();
  await expectNoCspViolations(page);
});

test("a failing autosave backs off: a few PUTs over 20 seconds, not one every 2", async ({ page }, info) => {
  const entry = await apiPost<{ id: string }>(page, "/entries", { type: "article", title: `Backoff ${unique(info)}` });
  await page.route(`**${API}/entries/${entry.id}/draft`, (route) => route.request().method() === "PUT"
    ? route.fulfill({ status: 503, contentType: "application/json", body: JSON.stringify({ message: "unavailable" }) })
    : route.fallback());
  const puts = countDraftPuts(page, entry.id);
  await open(page, `/content/article/${entry.id}`);
  await page.locator("#gp-entry-excerpt").fill("Never lands.");
  await expect(page.getByTestId("editor-state")).toHaveText("Couldn't save — retrying");
  await page.waitForTimeout(20_000);
  // Saves at about 2 s, then retries 2, 4 and 8 s apart.
  expect(puts.n).toBeGreaterThanOrEqual(3);
  expect(puts.n).toBeLessThanOrEqual(4);
});

test("an edit made while a save is in flight gets its own save; both land in the draft", async ({ page }, info) => {
  const entry = await apiPost<{ id: string }>(page, "/entries", { type: "article", title: `Overlap ${unique(info)}` });
  let release!: () => void;
  const held = new Promise<void>((r) => (release = r));
  let first = true;
  await page.route(`**${API}/entries/${entry.id}/draft`, async (route) => {
    if (route.request().method() === "PUT" && first) {
      first = false;
      await held;
    }
    await route.fallback();
  });
  await open(page, `/content/article/${entry.id}`);
  const state = page.getByTestId("editor-state");
  await page.locator("#gp-entry-title").fill("First edit");
  await expect(state).toHaveText("Saving…");
  await page.locator("#gp-entry-excerpt").fill("Second edit");
  await page.waitForTimeout(3_000);
  await expect(state).toHaveText("Saving…");
  release();
  // The first save lands, but the second edit is not saved yet.
  await expect(state).toHaveText("Unsaved changes");
  await expect(state).toHaveText(SAVED);
  const stored = await (await page.request.get(`${API}/entries/${entry.id}/draft`)).json();
  expect(stored.title).toBe("First edit");
  expect(stored.excerpt).toBe("Second edit");
});

test("an edit typed while Publish is in flight is not stale: it becomes a new draft", async ({ page }, info) => {
  const title = `Racing publish ${unique(info)}`;
  const entry = await apiPost<{ id: string }>(page, "/entries", { type: "article", title });
  let release!: () => void;
  const held = new Promise<void>((r) => (release = r));
  await page.route(`**${API}/entries/${entry.id}/publish`, async (route) => {
    await held;
    await route.fallback();
  });
  await open(page, `/content/article/${entry.id}`);
  const state = page.getByTestId("editor-state");
  await page.locator("#gp-entry-title").fill(`${title} v2`);
  await page.getByRole("button", { name: "Publish", exact: true }).click();
  await expect(page.getByRole("button", { name: "Publish", exact: true })).toHaveAttribute("aria-busy", "true");
  await page.locator("#gp-entry-excerpt").fill("Typed during publish.");
  await page.waitForTimeout(3_000);
  release();
  await expect.poll(async () => (await (await page.request.get(`${API}/entries/${entry.id}`)).json()).status).toBe("published");
  await expect(state).toHaveText(/^Draft saved \d/);
  await expect(page.getByText("Draft changes are saved but not live.")).toBeVisible();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.locator(".gp-editor__stale")).toHaveCount(0);
  const live = await (await page.request.get(`${API}/entries/${entry.id}`)).json();
  expect(live.status).toBe("published");
  expect(live.title).toBe(`${title} v2`);
  expect(live.excerpt).toBe("");
  const draft = await (await page.request.get(`${API}/entries/${entry.id}/draft`)).json();
  expect(draft.excerpt).toBe("Typed during publish.");
});

test("a clean load sends no PUT, rich text included, and a live entry with no draft has nothing to publish", async ({ page }, info) => {
  const title = `Clean ${unique(info)}`;
  const body = { type: "doc", content: [
    { type: "heading", attrs: { level: 2 }, content: [{ type: "text", text: "A heading" }] },
    { type: "paragraph", content: [{ type: "text", text: "Some " }, { type: "text", marks: [{ type: "bold" }], text: "bold" }, { type: "text", text: " words." }] },
  ] };
  const entry = await apiPost<{ id: string }>(page, "/entries", { type: "article", title, status: "published", body });
  const puts = countDraftPuts(page, entry.id);
  await open(page, `/content/article/${entry.id}`);
  await expect(page.locator("#gp-entry-body")).toContainText("Some bold words.");
  await page.waitForTimeout(4_000);
  expect(puts.n).toBe(0);
  await expect(page.getByTestId("editor-state")).toHaveText("Live and up to date");
  await expect(page.getByRole("button", { name: /^Publish/ })).toHaveCount(0);
});

/** Records every text the status regions take, so a spec can check what was announced. */
async function recordAnnouncements(page: Page) {
  await page.evaluate(() => {
    const w = window as unknown as { announced: string[] };
    w.announced = [];
    const observer = new MutationObserver(() => {
      for (const el of document.querySelectorAll('[role="status"]')) {
        const t = el.textContent ?? "";
        if (t && w.announced[w.announced.length - 1] !== t) w.announced.push(t);
      }
    });
    observer.observe(document.body, { subtree: true, childList: true, characterData: true });
  });
}
const announced = (page: Page) => page.evaluate(() => (window as unknown as { announced: string[] }).announced);

test("Preview: a full-viewport dialog of an edit typed a moment before; Escape and Close return focus; typing is not announced", async ({ page }, info) => {
  const title = `Previewed ${unique(info)}`;
  const entry = await apiPost<{ id: string }>(page, "/entries", { type: "article", title });
  await open(page, `/content/article/${entry.id}`);
  await expect(heading(page, title)).toBeVisible();
  await recordAnnouncements(page);

  // Typing waits out the autosave delay quietly: the state line says so, the
  // status region says nothing.
  const typed = `${title} typed`;
  await page.locator("#gp-entry-title").fill(typed);
  const state = page.getByTestId("editor-state");
  await expect(state).toHaveText("Unsaved changes");
  await expect(state).toHaveClass(/gp-editor__state--quiet/);
  expect(await announced(page)).toEqual([]);

  // Preview, inside the delay: the pending autosave lands first.
  const previewButton = page.getByRole("button", { name: "Preview", exact: true });
  await previewButton.click();
  const dialog = page.getByRole("dialog", { name: "Preview" });
  await expect(dialog).toBeVisible();
  const frame = page.frameLocator(".gp-preview__frame");
  await expect(frame.getByRole("heading", { level: 1, name: typed })).toBeVisible();
  await expect(page.locator(".gp-preview__frame")).toHaveAttribute("sandbox", "allow-same-origin");
  expect(await announced(page)).not.toContain("Unsaved changes");
  for (const t of await announced(page)) expect(t).toMatch(/^(Saved \d|Saving…|Couldn't save)/);
  const vp = page.viewportSize()!;
  const box = (await dialog.boundingBox())!;
  expect(box).toEqual({ x: 0, y: 0, width: vp.width, height: vp.height });
  await expectAxeClean(page);

  // Reload fetches the preview again.
  const refetched = page.waitForRequest((r) => r.url().includes(`/studio/preview/${entry.id}`));
  await dialog.getByRole("button", { name: "Reload" }).click();
  await refetched;
  await expect(frame.getByRole("heading", { level: 1, name: typed })).toBeVisible();

  // Escape closes it, and focus is back on Preview.
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  await expect(previewButton).toBeFocused();
  // Chromium fires the dialog's close event at the next animation frame,
  // which headless runs only on demand: let it land before reopening.
  await page.evaluate(() => new Promise((done) => requestAnimationFrame(done)));

  // Close does the same, opened and closed from the keyboard.
  await previewButton.focus();
  await page.keyboard.press("Enter");
  await expect(dialog).toBeVisible();
  await dialog.getByRole("button", { name: "Close" }).focus();
  await page.keyboard.press("Enter");
  await expect(dialog).toBeHidden();
  await expect(previewButton).toBeFocused();

  // With focus inside the framed page, Escape goes to the page (it has no
  // scripts to pass it on) and the dialog stays open in every engine; Close
  // stays visible and closes it.
  await previewButton.click();
  await expect(frame.getByRole("heading", { level: 1, name: typed })).toBeVisible();
  await frame.locator("body").click({ position: { x: 5, y: 5 } });
  await page.keyboard.press("Escape");
  await expect(dialog).toBeVisible();
  await dialog.getByRole("button", { name: "Close" }).click();
  await expect(dialog).toBeHidden();
  await expect(previewButton).toBeFocused();

  // At 390 px the dialog still fills the viewport.
  await page.setViewportSize({ width: 390, height: 844 });
  await previewButton.click();
  await expect(frame.getByRole("heading", { level: 1, name: typed })).toBeVisible();
  expect(await dialog.boundingBox()).toEqual({ x: 0, y: 0, width: 390, height: 844 });
  await expectAxeClean(page);
  await page.keyboard.press("Escape");
  await expect(previewButton).toBeFocused();
  await expectNoCspViolations(page);
});

test("Preview waits for the pending save, and stays closed when it is refused", async ({ page }, info) => {
  const title = `Refused preview ${unique(info)}`;
  const entry = await apiPost<{ id: string }>(page, "/entries", { type: "article", title });
  // Drafts are lenient (required fields are checked on publish), so the
  // refusal is the server's answer stood in for.
  await page.route(`**${API}/entries/${entry.id}/draft`, (route) => route.request().method() === "PUT"
    ? route.fulfill({ status: 400, contentType: "application/json", body: JSON.stringify({
        message: "validation failed", code: "validation_failed", fields: [{ field: "title", message: "Title is required." }] }) })
    : route.fallback());
  await open(page, `/content/article/${entry.id}`);
  await expect(heading(page, title)).toBeVisible();
  const titleInput = page.locator("#gp-entry-title");
  await titleInput.fill("");
  await page.getByRole("button", { name: "Preview", exact: true }).click();
  await expect(page.locator("#gp-entry-title-error")).toHaveText("Title is required.");
  await expect(titleInput).toHaveAttribute("aria-invalid", "true");
  await expect(titleInput).toBeFocused();
  await expect(page.getByRole("dialog", { name: "Preview" })).toBeHidden();
  await expectNoCspViolations(page);
});

test("View on site opens the live page from the list and the editor, and says when it lags the draft", async ({ page }, info) => {
  const title = `On site ${unique(info)}`;
  const live = await apiPost<{ id: string; slug: string; url: string }>(page, "/entries", { type: "article", title, status: "published" });
  expect(live.url).toBe(`/articles/${live.slug}`);
  const draft = await apiPost<{ id: string }>(page, "/entries", { type: "article", title: `${title} draft` });

  // The list: a published row links to its page, a draft row does not.
  await open(page, `/content/article?q=${encodeURIComponent(title)}`);
  const liveRow = page.locator("tbody tr").filter({ has: page.getByRole("link", { name: title, exact: true }) });
  const draftRow = page.locator("tbody tr").filter({ has: page.getByRole("link", { name: `${title} draft` }) });
  await expect(draftRow).toHaveCount(1);
  await expect(draftRow.getByRole("link", { name: /^View on site/ })).toHaveCount(0);
  const rowLink = liveRow.getByRole("link", { name: `View on site for ${title} (opens in a new tab)` });
  await expect(rowLink).toHaveAttribute("target", "_blank");
  const [fromList] = await Promise.all([page.waitForEvent("popup"), rowLink.click()]);
  await expect(fromList.getByRole("heading", { level: 1, name: title })).toBeVisible();
  expect(new URL(fromList.url()).pathname).toBe(live.url);
  await fromList.close();
  await expectAxeClean(page);

  // The editor: the link, and once a draft is pending, the note.
  await open(page, `/content/article/${live.id}`);
  await expect(heading(page, title)).toBeVisible();
  const editorLink = page.getByRole("link", { name: "View on site (opens in a new tab)" });
  await expect(editorLink).toHaveAttribute("href", live.url);
  await expect(page.locator("#gp-editor-live-note")).toHaveCount(0);
  await page.locator("#gp-entry-title").fill(`${title} retitled`);
  await expect(page.locator("#gp-editor-live-note")).toHaveText("The live page; preview shows your changes.");
  await expect(editorLink).toHaveAttribute("aria-describedby", "gp-editor-live-note");
  await expect(page.getByTestId("editor-state")).toHaveText(SAVED);
  const [fromEditor] = await Promise.all([page.waitForEvent("popup"), editorLink.click()]);
  await expect(fromEditor.getByRole("heading", { level: 1, name: title })).toBeVisible();
  await fromEditor.close();
  await expectAxeClean(page);

  // A never-published entry has no live page to link to.
  await open(page, `/content/article/${draft.id}`);
  await expect(heading(page, `${title} draft`)).toBeVisible();
  await expect(page.getByRole("link", { name: /^View on site/ })).toHaveCount(0);
  await expectNoCspViolations(page);
});
