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

test("list, create, edit every kind, save, publish, field error, delete", async ({ page }, info) => {
  const run = unique(info);
  const related = await apiPost<{ id: string }>(page, "/entries", { type: "page", title: `Related ${run}`, status: "published" });
  const topics = await apiPost<{ id: string }>(page, "/terms", { kind: "category", name: `Topics ${run}` });
  const news = await apiPost<{ id: string }>(page, "/terms", { kind: "category", name: `News ${run}`, parent_id: topics.id });
  const tag = await apiPost<{ id: string }>(page, "/terms", { kind: "tag", name: `Tagged ${run}` });

  // Home → list.
  await open(page, "/");
  await expect(heading(page, "Content")).toBeVisible();
  await expect(page).toHaveTitle("Content · Acme admin");
  await expectAxeClean(page);
  await page.getByRole("navigation", { name: "Content" }).getByRole("link", { name: "Showcases" }).click();
  await expect(heading(page, "Showcases")).toBeFocused();
  await expect(page.getByRole("link", { name: "Showcases" })).toHaveAttribute("aria-current", "page");
  await expectAxeClean(page);

  // Create from a title alone.
  await page.getByRole("link", { name: "New showcase" }).click();
  await expect(heading(page, "New showcase")).toBeVisible();
  await expectAxeClean(page);
  const title = `Showcase ${run}`;
  await page.getByLabel("Title").fill(title);
  await page.getByRole("button", { name: "Create showcase" }).click();
  await expect(heading(page, title)).toBeVisible();
  await expect(page).toHaveURL(/\/studio\/showcase\/[^/]+$/);
  const editorUrl = page.url();
  await expectAxeClean(page);

  // The spine.
  const body = page.locator("#gp-entry-body");
  await body.click();
  await page.keyboard.type("The body text.");
  await page.locator("#gp-entry-excerpt").fill("A short summary.");
  await page.getByLabel("Template").selectOption("wide");
  // Terms: a nested category and a tag.
  await page.getByRole("group", { name: "Categories" }).getByLabel(`News ${run}`).check();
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

  await expect(page.getByTestId("editor-state")).toHaveText("Unsaved changes");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByTestId("editor-state")).toHaveText("Saved as a draft. Publish to put it on the site.");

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
  await expect(page.getByRole("group", { name: "Categories" }).getByLabel(`News ${run}`)).toBeChecked();
  await expect(page.getByRole("group", { name: "Categories" }).getByLabel(`Topics ${run}`)).not.toBeChecked();
  await expect(page.getByRole("group", { name: "Tags" }).getByLabel(`Tagged ${run}`)).toBeChecked();
  // Never published: the draft is the whole entry, so there is no "not live" note.
  await expect(page.getByText("Draft changes are saved but not live.")).toHaveCount(0);
  await expect(page.getByTestId("editor-state")).toHaveText("");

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

  await page.goto(`/showcases/${slug}`);
  await expect(page.getByRole("heading", { level: 1, name: title })).toBeVisible();
  await expect(page.getByText("The body text.")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Section heading" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Nested callout" })).toBeVisible();

  // A server-side field error lands on its editor: an empty required question
  // inside a new FAQ item, refused at publish.
  await open(page, `/showcase/${id}`);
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

test("create shows a taken slug on the title field", async ({ page }, info) => {
  const title = `Taken ${unique(info)}`;
  await apiPost(page, "/entries", { type: "article", title });
  await open(page, "/article/new");
  const input = page.getByLabel("Title");
  await input.fill(title);
  await page.getByRole("button", { name: "Create article" }).click();
  await expect(input).toHaveAttribute("aria-invalid", "true");
  await expect(input).toBeFocused();
  await expect(page.getByText("An entry with this title's slug already exists. Choose a different title.")).toBeVisible();
  await expect(input).toHaveAttribute("aria-describedby", /gp-new-title-error/);
  await expectAxeClean(page);
  await expectNoCspViolations(page);
});

test("list: search, status filter, order and load more", async ({ page }, info) => {
  const run = `Bulk ${unique(info)}`;
  for (let i = 0; i < 23; i++) {
    await apiPost(page, "/entries", { type: "article", title: `${run} ${String(i).padStart(2, "0")}`, status: i % 4 === 0 ? "published" : "draft" });
  }
  await open(page, "/article");
  await expect(heading(page, "Articles")).toBeVisible();
  // The search runs after a pause in typing; wait for its answer (the
  // unfiltered first page looks the same: these are the newest articles).
  const searched = page.waitForResponse((r) => new URL(r.url()).searchParams.get("q") === run);
  await page.getByLabel("Search titles").fill(run);
  await searched;
  const rows = page.locator("tbody tr");
  await expect(rows.first().getByRole("link")).toHaveText(`${run} 22`);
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

  await page.getByLabel("Status").selectOption("");
  await page.getByLabel("Order").selectOption("created_at:asc");
  await expect(rows.first().getByRole("link")).toHaveText(`${run} 00`);

  await page.getByLabel("Search titles").fill(`${run} nothing`);
  await expect(page.getByText("No articles match.")).toBeVisible();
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

  await open(page, "/article");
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
  await tabTo(page.getByRole("button", { name: "Save", exact: true }));
  await page.keyboard.press("Enter");
  await expect(page.getByTestId("editor-state")).toHaveText("Saved as a draft. Publish to put it on the site.");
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

test("unsaved changes are guarded, and unknown paths are Not found", async ({ page }, info) => {
  const guarded = `Guarded ${unique(info)}`;
  const entry = await apiPost<{ id: string }>(page, "/entries", { type: "page", title: guarded });
  await open(page, `/page/${entry.id}`);
  await expect(page.getByRole("button", { name: "Choose parent" })).toBeVisible();
  await expect(page.getByLabel("Menu order")).toHaveValue("0");
  await page.locator("#gp-entry-title").fill("Changed");
  await expect(page.getByTestId("editor-state")).toHaveText("Unsaved changes");

  // Leaving through an in-app link asks first; dismissing stays.
  page.once("dialog", (d) => void d.dismiss());
  await page.getByRole("navigation", { name: "Content" }).getByRole("link", { name: "Articles" }).click();
  await expect(page).toHaveURL(new RegExp(`/studio/page/${entry.id}$`));
  await expect(page.locator("#gp-entry-title")).toHaveValue("Changed");
  page.once("dialog", (d) => void d.accept());
  await page.getByRole("navigation", { name: "Content" }).getByRole("link", { name: "Articles" }).click();
  await expect(heading(page, "Articles")).toBeVisible();

  // Back asks too: dismissing keeps the editor, its edits and its URL.
  await open(page, "/page");
  await page.getByRole("link", { name: guarded, exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`/studio/page/${entry.id}$`));
  await page.locator("#gp-entry-title").fill("Changed again");
  const asked: string[] = [];
  page.once("dialog", (d) => { asked.push(d.type()); void d.dismiss(); });
  await page.goBack();
  await expect.poll(() => asked).toEqual(["confirm"]);
  await expect(page).toHaveURL(new RegExp(`/studio/page/${entry.id}$`));
  await expect(page.locator("#gp-entry-title")).toHaveValue("Changed again");
  await expect(page.getByTestId("editor-state")).toHaveText("Unsaved changes");
  page.once("dialog", (d) => void d.accept());
  await page.goBack();
  await expect(heading(page, "Pages")).toBeVisible();
  await expect(page).toHaveURL(/\/studio\/page$/);

  await open(page, "/nothing/here/at/all");
  await expect(heading(page, "Not found")).toBeVisible();
  await expectAxeClean(page);
  await open(page, `/page/no-such-entry`);
  await expect(heading(page, "Entry not found")).toBeVisible();
  await expectNoCspViolations(page);
});

test("a 401 on Save keeps the edits and offers sign-in in a new tab", async ({ page }, info) => {
  const title = `Session ${unique(info)}`;
  const entry = await apiPost<{ id: string }>(page, "/entries", { type: "article", title });
  await open(page, `/article/${entry.id}`);
  await expect(heading(page, title)).toBeVisible();
  const draft = `**${API}/entries/${entry.id}/draft`;
  await page.route(draft, (route) => route.request().method() === "PUT"
    ? route.fulfill({ status: 401, contentType: "application/json", body: JSON.stringify({ message: "unauthenticated", code: "unauthenticated" }) })
    : route.fallback());

  await page.locator("#gp-entry-excerpt").fill("Kept through a lapsed session.");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  const alert = page.locator(".gp-editor__form-error");
  await expect(alert).toContainText("Your session ended. Sign in again in a new tab, then retry.");
  const signIn = alert.getByRole("link", { name: "Sign in (opens a new tab)" });
  await expect(signIn).toHaveAttribute("target", "_blank");
  await expect(signIn).toHaveAttribute("rel", "noopener");
  await expect(signIn).toHaveAttribute("href", `/login?return_to=${encodeURIComponent(`/studio/article/${entry.id}`)}`);
  // Still on the editor, edits intact and still guarded.
  await expect(heading(page, title)).toBeVisible();
  await expect(page.locator("#gp-entry-excerpt")).toHaveValue("Kept through a lapsed session.");
  await expect(page.getByTestId("editor-state")).toHaveText("Unsaved changes");
  await expectAxeClean(page);

  // Signed in again elsewhere: the retry saves.
  await page.unroute(draft);
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByTestId("editor-state")).toHaveText("Saved as a draft. Publish to put it on the site.");
  await expect(alert).toHaveCount(0);
  const stored = await (await page.request.get(`${API}/entries/${entry.id}/draft`)).json();
  expect(stored.excerpt).toBe("Kept through a lapsed session.");
  await expectNoCspViolations(page);
});
