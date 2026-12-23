import { expect, test, type Locator, type Page } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";

// A 3×2 red PNG, so the server can sniff and measure a real image.
const PNG = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAMAAAACCAIAAAASFvFNAAAAEklEQVR4nGP4z8DAwMDAwMAAAB7xA/0K2L5KAAAAAElFTkSuQmCC",
  "base64",
);
const API = "/studio/api";
const JSON_HEADERS = { "Content-Type": "application/json" };
// examples/cms keeps the default upload cap.
const MAX_UPLOAD_BYTES = 32 << 20;

/** A run-unique, filename-safe suffix, so the three engines share one database without clashing. */
const unique = (info: { project: { name: string } }) => `${info.project.name}-${Date.now()}`;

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
const uploadRow = (page: Page, name: string) => page.getByRole("list", { name: "Uploads" }).getByRole("listitem").filter({ hasText: name });
const tile = (page: Page, name: string) => page.getByRole("list", { name: "Files" }).getByRole("button", { name });

/** Uploads a PNG through the API and returns the asset. */
async function apiUpload(page: Page, name: string): Promise<{ id: string; url: string }> {
  const res = await page.request.post(API + "/media", { multipart: { file: { name, mimeType: "image/png", buffer: PNG } } });
  expect(res.ok(), await res.text()).toBe(true);
  return (await res.json()) as { id: string; url: string };
}

/** Answers every GET of the media list with pages of size, the limit on the request. */
async function pageMediaBy(page: Page, size: number) {
  await page.route((u) => u.pathname === `${API}/media`, (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const u = new URL(route.request().url());
    u.searchParams.set("limit", String(size));
    return route.continue({ url: u.href });
  });
}

test("keyboard only: upload two files and set alt text in place; the image picker shows them", async ({ page, browserName }, info) => {
  // macOS WebKit, like Safari by default, moves Tab only between form fields;
  // Option+Tab reaches links and buttons.
  const tab = browserName === "webkit" ? "Alt+Tab" : "Tab";
  const tabTo = async (target: Locator, back = false) => {
    for (let i = 0; i < 80; i++) {
      if (await target.evaluate((el) => el === document.activeElement)) return;
      await page.keyboard.press(back ? `Shift+${tab}` : tab);
    }
    throw new Error(`Tab never reached ${target}`);
  };
  const run = unique(info);
  const names = [`keys-one-${run}.png`, `keys-two-${run}.png`];

  await open(page, "/");
  await tabTo(page.getByRole("navigation", { name: "Admin" }).getByRole("link", { name: "Media" }));
  await page.keyboard.press("Enter");
  await expect(heading(page, "Media")).toBeFocused();
  await expect(page).toHaveURL(/\/studio\/media$/);
  await expect(page.getByRole("link", { name: "Media" })).toHaveAttribute("aria-current", "page");

  await tabTo(page.getByLabel("Choose files"));
  const chooser = page.waitForEvent("filechooser");
  await page.keyboard.press("Space");
  await (await chooser).setFiles(names.map((name) => ({ name, mimeType: "image/png", buffer: PNG })));
  for (const name of names) await expect(uploadRow(page, name)).toContainText("Uploaded");
  // Newest first: the second file leads the grid.
  const grid = page.getByRole("list", { name: "Files" }).getByRole("button");
  await expect(grid.first()).toHaveAccessibleName(names[1]!);
  await expectAxeClean(page);

  for (const [i, name] of names.entries()) {
    await tabTo(page.getByRole("textbox", { name: `Alt text for ${name}` }));
    await page.keyboard.type(`Red square ${i + 1} ${run}`);
    await page.keyboard.press("Enter");
    await expect(uploadRow(page, name)).toContainText("Saved.");
  }
  // Library tiles keep the filename; the alt text describes the image, not the file.
  await expect(tile(page, names[0]!)).toBeVisible();
  await expect(tile(page, `Red square 1 ${run}`)).toHaveCount(0);
  const listed = (await (await page.request.get(`${API}/media?q=${encodeURIComponent(`keys-one-${run}`)}`)).json()) as { items: { alt: string; width: number }[] };
  expect(listed.items).toHaveLength(1);
  expect(listed.items[0]).toMatchObject({ alt: `Red square 1 ${run}`, width: 3 });
  await expectNoCspViolations(page);

  // The image field's picker lists them, found by filename.
  const entry = await page.request.post(API + "/entries", { data: { type: "showcase", title: `Picker ${run}` }, headers: JSON_HEADERS });
  const { id } = (await entry.json()) as { id: string };
  await open(page, `/content/showcase/${id}`);
  await page.getByRole("button", { name: "Choose image Hero image" }).click();
  const picker = page.getByRole("dialog", { name: "Choose an image" });
  await picker.getByLabel("Search filenames").fill(`keys-two-${run}`);
  await expect(picker.getByRole("list", { name: "Images" }).getByRole("button")).toHaveCount(1);
  await picker.getByLabel("Search filenames").fill(run);
  const images = picker.getByRole("list", { name: "Images" }).getByRole("button");
  await expect(images).toHaveCount(2);
  await expect(images.first()).toHaveAccessibleName(`Red square 2 ${run}`);
  await images.first().click();
  await expect(picker).toBeHidden();
  await expect(page.getByRole("button", { name: "Change image Hero image" })).toBeVisible();
  await expectNoCspViolations(page);
});

test("paging: Load more past the first page, and a filename search kept in the URL", async ({ page }, info) => {
  const run = unique(info);
  for (const n of ["a", "b", "c"]) await apiUpload(page, `paged-${n}-${run}.png`);
  await pageMediaBy(page, 2);

  await open(page, `/media?q=${encodeURIComponent(run)}`);
  await expect(heading(page, "Media")).toBeVisible();
  await expect(page.getByLabel("Search filenames")).toHaveValue(run);
  const tiles = page.getByRole("list", { name: "Files" }).getByRole("button");
  await expect(tiles).toHaveCount(2);
  await expect(tiles.first()).toHaveAccessibleName(`paged-c-${run}.png`);
  const more = page.getByRole("button", { name: "Load more" });
  await more.click();
  await expect(tiles).toHaveCount(3);
  await expect(tiles.last()).toHaveAccessibleName(`paged-a-${run}.png`);
  await expect(more).toHaveCount(0);
  await expectAxeClean(page);

  await page.getByLabel("Search filenames").fill(`PAGED-B-${run}`);
  await expect(page).toHaveURL((u) => u.searchParams.get("q") === `PAGED-B-${run}`);
  await expect(tiles).toHaveCount(1);
  await expect(tiles.first()).toHaveAccessibleName(`paged-b-${run}.png`);
  await page.getByLabel("Search filenames").fill(`nothing-${run}`);
  await expect(page.getByText("No files match.")).toBeVisible();
  await expectNoCspViolations(page);
});

test("the image picker says when a page held no images, and Load more looks further", async ({ page }, info) => {
  const run = unique(info);
  await apiUpload(page, `picker-${run}.png`);
  const pdf = await page.request.post(API + "/media", { multipart: { file: { name: `picker-${run}.pdf`, mimeType: "application/pdf", buffer: Buffer.from("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n") } } });
  expect(pdf.ok(), await pdf.text()).toBe(true);
  const entry = await page.request.post(API + "/entries", { data: { type: "showcase", title: `Picker pages ${run}` }, headers: JSON_HEADERS });
  const { id } = (await entry.json()) as { id: string };
  await pageMediaBy(page, 1);

  await open(page, `/content/showcase/${id}`);
  await page.getByRole("button", { name: "Choose image Hero image" }).click();
  const picker = page.getByRole("dialog", { name: "Choose an image" });
  await picker.getByLabel("Search filenames").fill(`picker-${run}`);
  // The newest match is the PDF: the first page holds no image.
  await expect(picker.getByText("No images here yet. Load more to look further.")).toBeVisible();
  await picker.getByRole("button", { name: "Load more" }).click();
  await expect(picker.getByRole("list", { name: "Images" }).getByRole("button")).toHaveCount(1);
  await expect(picker.getByText("No images here yet.")).toHaveCount(0);
  await expectNoCspViolations(page);
});

test("refusals land on their rows: an empty file, non-image bytes named .png (400), a file over the cap (413)", async ({ page }, info) => {
  const run = unique(info);
  const empty = `empty-${run}.png`;
  const fake = `fake-${run}.png`;
  const big = `big-${run}.png`;
  const fine = `fine-${run}.png`;

  await open(page, "/media");
  await expect(heading(page, "Media")).toBeVisible();
  // Exactly the cap: the browser lets it go, and the multipart framing takes the body over.
  const bigBytes = Buffer.alloc(MAX_UPLOAD_BYTES);
  PNG.copy(bigBytes);
  await page.getByLabel("Choose files").setInputFiles([
    { name: empty, mimeType: "image/png", buffer: Buffer.alloc(0) },
    { name: fake, mimeType: "image/png", buffer: Buffer.from("plain words, not a picture") },
    { name: big, mimeType: "image/png", buffer: bigBytes },
    { name: fine, mimeType: "image/png", buffer: PNG },
  ]);
  await expect(uploadRow(page, empty)).toContainText("The file is empty.");
  await expect(uploadRow(page, empty).getByRole("button", { name: /Retry/ })).toHaveCount(0);
  await expect(uploadRow(page, fake)).toContainText("Failed");
  await expect(uploadRow(page, fake)).toContainText(/Couldn't upload the file: unsupported file type/);
  // The file itself is refused: retrying would send the same bytes.
  await expect(uploadRow(page, fake).getByRole("button", { name: /Retry/ })).toHaveCount(0);
  await expect(uploadRow(page, big)).toContainText("upload too large", { timeout: 60_000 });
  await expect(uploadRow(page, big).getByRole("button", { name: /Retry/ })).toHaveCount(0);
  // The queue went on past each failure.
  await expect(uploadRow(page, fine)).toContainText("Uploaded");
  await expect(tile(page, fine)).toBeVisible();
  await expect(tile(page, fake)).toHaveCount(0);
  await expectAxeClean(page);
  await expectNoCspViolations(page);
});

test("a 401 stops the queue and keeps the rows; leaving asks while files wait; Retry resumes", async ({ page }, info) => {
  const run = unique(info);
  const first = `first-${run}.png`;
  const second = `second-${run}.png`;
  await open(page, "/media");
  await expect(heading(page, "Media")).toBeVisible();
  // The upload is held until the test has seen it in progress, then answered 401.
  let release!: () => void;
  const held = new Promise<void>((r) => { release = r; });
  const mediaApi = (u: URL) => u.pathname === `${API}/media`;
  await page.route(mediaApi, async (route) => {
    if (route.request().method() !== "POST") return route.fallback();
    await held;
    return route.fulfill({ status: 401, contentType: "application/json", body: JSON.stringify({ message: "unauthenticated", code: "unauthenticated" }) });
  });

  await page.getByLabel("Choose files").setInputFiles([
    { name: first, mimeType: "image/png", buffer: PNG },
    { name: second, mimeType: "image/png", buffer: PNG },
  ]);
  // One at a time: the first uploads (indeterminate), the second waits.
  const progress = uploadRow(page, first).getByRole("progressbar", { name: "Uploading…" });
  await expect(progress).toBeVisible();
  expect(await progress.getAttribute("value")).toBeNull();
  await expect(uploadRow(page, second)).toContainText("Waiting");
  await expect(uploadRow(page, second).getByRole("button", { name: `Cancel ${second}` })).toBeVisible();
  await expectAxeClean(page);
  release();
  await expect(uploadRow(page, first)).toContainText("Stopped: your session ended.");
  await expect(uploadRow(page, second)).toContainText("Waiting");
  const alert = page.locator(".gp-media__upload [role=alert]");
  await expect(alert).toContainText("Your session ended. Sign in again in a new tab, then retry.");
  await expect(alert.getByRole("link", { name: "Sign in (opens a new tab)" })).toHaveAttribute("target", "_blank");
  await expectAxeClean(page);

  // The waiting file holds a leave guard.
  const asked: string[] = [];
  page.once("dialog", (d) => { asked.push(d.type()); void d.dismiss(); });
  await page.getByRole("navigation", { name: "Admin" }).getByRole("link", { name: "Tags" }).click();
  await expect.poll(() => asked).toEqual(["confirm"]);
  await expect(heading(page, "Media")).toBeVisible();

  // Cancel takes a waiting file off the queue; Retry resumes the rest.
  await page.unroute(mediaApi);
  await uploadRow(page, second).getByRole("button", { name: `Cancel ${second}` }).click();
  await expect(uploadRow(page, second)).toHaveCount(0);
  await uploadRow(page, first).getByRole("button", { name: `Retry ${first}` }).click();
  await expect(uploadRow(page, first)).toContainText("Uploaded");
  await expect(alert).toHaveCount(0);
  // Nothing waits: leaving is free.
  await page.getByRole("navigation", { name: "Admin" }).getByRole("link", { name: "Tags" }).click();
  await expect(heading(page, "Tags")).toBeVisible();
  await expectNoCspViolations(page);
});

test("detail: edit alt text, copy the URL (and its fallback), Escape closes only the confirm, delete; a page that used the file still renders", async ({ page, browserName }, info) => {
  const run = unique(info);
  const name = `detail-${run}.png`;
  const asset = await apiUpload(page, name);
  const entry = await page.request.post(API + "/entries", { data: { type: "showcase", title: `Uses ${run}`, status: "published", fields: { hero: asset.id } }, headers: JSON_HEADERS });
  expect(entry.ok(), await entry.text()).toBe(true);
  const { slug } = (await entry.json()) as { slug: string };
  expect((await page.request.get(`/showcase/${slug}`)).status()).toBe(200);

  await open(page, `/media?q=${encodeURIComponent(name)}`);
  await tile(page, name).click();
  const detail = page.getByRole("dialog", { name });
  await expect(detail.getByLabel("Alt text")).toBeFocused();
  await expect(detail).toContainText("3 × 2 pixels");
  await expect(detail).toContainText("image/png");
  await expectAxeClean(page);

  const alt = `A red square ${run}`;
  await detail.getByLabel("Alt text").fill(alt);
  await detail.getByRole("button", { name: "Save alt text" }).click();
  await expect(detail.getByRole("status").filter({ hasText: "Saved." })).toBeVisible();
  await expect(tile(page, name)).toHaveCount(1);

  // Copy URL writes the absolute address.
  await page.evaluate(() => {
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: async (t: string) => { (window as unknown as { copied: string }).copied = t; } } });
  });
  await detail.getByRole("button", { name: "Copy URL" }).click();
  await expect(detail.getByRole("status").filter({ hasText: "Copied" })).toBeVisible();
  const copied = await page.evaluate(() => (window as unknown as { copied: string }).copied);
  expect(new URL(copied).pathname).toBe(asset.url);
  expect(new URL(copied).origin).toBe(new URL(page.url()).origin);
  // Refused by the browser: the address in a read-only field, selected.
  await page.evaluate(() => {
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: async () => { throw new DOMException("denied", "NotAllowedError"); } } });
  });
  await detail.getByRole("button", { name: "Copy URL" }).click();
  await expect(detail.getByRole("status").filter({ hasText: "Copy failed" })).toBeVisible();
  const field = detail.getByLabel("File address");
  await expect(field).toHaveValue(copied);
  await expect(field).toHaveAttribute("readonly", "");
  await expectAxeClean(page);

  // Escape in the confirm closes the confirm only.
  await detail.getByRole("button", { name: "Delete file" }).click();
  const confirm = page.getByRole("dialog", { name: `Delete “${name}”?` });
  await expect(confirm).toContainText("Entries using this file will show nothing in its place.");
  await expect(confirm.getByRole("button", { name: "Cancel" })).toBeFocused();
  await expectAxeClean(page);
  await page.keyboard.press("Escape");
  await expect(confirm).toBeHidden();
  await expect(detail).toBeVisible();
  // Focus goes back into the detail dialog: to Delete file, its invoker, except
  // in WebKit, where a click does not focus a button.
  if (browserName === "webkit") expect(await detail.evaluate((d) => d.contains(document.activeElement))).toBe(true);
  else await expect(detail.getByRole("button", { name: "Delete file" })).toBeFocused();

  await detail.getByRole("button", { name: "Delete file" }).click();
  await confirm.getByRole("button", { name: "Delete file" }).click();
  await expect(detail).toBeHidden();
  await expect(heading(page, "Media")).toBeFocused();
  await expect(tile(page, name)).toHaveCount(0);
  expect((await page.request.get(`${API}/media/${asset.id}`)).status()).toBe(404);
  // The entry that used it still renders.
  expect((await page.request.get(`/showcase/${slug}`)).status()).toBe(200);
  await expectNoCspViolations(page);
});
