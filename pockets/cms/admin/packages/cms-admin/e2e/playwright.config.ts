import { defineConfig, devices } from "@playwright/test";
import { mkdtempSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

// examples/cms serves the built admin (e2e/build.mjs, BASE=/studio) through
// cms.AdminHandler at /studio, with the admin API at /studio/api, over a fresh
// local libsql file each run. Playwright runs the migrations, then the server.
// The port and scratch directory are chosen once, in the runner, and reach the
// workers through the environment.
const here = dirname(fileURLToPath(import.meta.url));
process.env.CMS_ADMIN_E2E_PORT ??= String(await freePort());
process.env.CMS_ADMIN_E2E_DIR ??= mkdtempSync(join(tmpdir(), "cms-admin-e2e-"));
const PORT = process.env.CMS_ADMIN_E2E_PORT;
const dir = process.env.CMS_ADMIN_E2E_DIR;
const baseURL = `http://127.0.0.1:${PORT}`;

export default defineConfig({
  testDir: "./tests",
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 2 : 0,
  // One server and one database: run serially.
  workers: 1,
  reporter: [["list"]],
  timeout: 90_000,
  expect: { timeout: 10_000 },
  use: { baseURL, trace: "retain-on-failure" },
  projects: [
    { name: "chromium", use: { ...devices["Desktop Chrome"] } },
    { name: "firefox", use: { ...devices["Desktop Firefox"] } },
    { name: "webkit", use: { ...devices["Desktop Safari"] } },
  ],
  webServer: {
    command: "go run ./workshop/migrations && go run ./cmd/server",
    cwd: join(here, "..", "..", "..", "..", "..", "..", "examples", "cms"),
    url: `${baseURL}/healthz`,
    env: {
      APP_RUNTIME_MODE: "development",
      PORT,
      TURSO_DATABASE_URL: `file:${join(dir, "cms.db")}`,
      TURSO_AUTH_TOKEN: "",
      MEDIA_DIR: join(dir, "media"),
      CMS_ADMIN_PATH: "studio",
      CMS_ADMIN_SHOWCASE: "1",
      CMS_ADMIN_DIST: join(here, "dist"),
    },
    reuseExistingServer: false,
    timeout: 180_000,
  },
});

function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const s = createServer();
    s.once("error", reject);
    s.listen(0, "127.0.0.1", () => {
      const { port } = s.address() as { port: number };
      s.close(() => resolve(port));
    });
  });
}
