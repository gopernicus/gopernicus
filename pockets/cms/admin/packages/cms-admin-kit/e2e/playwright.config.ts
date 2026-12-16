import { defineConfig, devices } from "@playwright/test";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

// The examples/minimal kit demo (CMS_KIT_DEMO=1, in-memory store) serves the
// built harness through cms.AdminHandler at /studio and the admin API at
// /studio/api. Playwright starts it; the port is overridable.
const here = dirname(fileURLToPath(import.meta.url));
const PORT = process.env.KIT_E2E_PORT ?? "18091";
const baseURL = `http://127.0.0.1:${PORT}`;

export default defineConfig({
  testDir: "./tests",
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 2 : 0,
  // One server with shared in-memory state: run serially.
  workers: 1,
  reporter: [["list"]],
  timeout: 60_000,
  expect: { timeout: 10_000 },
  use: { baseURL, trace: "retain-on-failure" },
  projects: [
    { name: "chromium", use: { ...devices["Desktop Chrome"] } },
    { name: "firefox", use: { ...devices["Desktop Firefox"] } },
    { name: "webkit", use: { ...devices["Desktop Safari"] } },
  ],
  webServer: {
    command: "go run ./cmd/server",
    cwd: join(here, "..", "..", "..", "..", "..", "..", "examples", "minimal"),
    url: `${baseURL}/healthz`,
    env: {
      APP_RUNTIME_MODE: "development",
      PORT,
      CMS_KIT_DEMO: "1",
      CMS_ADMIN_DIST: join(here, "dist"),
    },
    reuseExistingServer: false,
    timeout: 180_000,
  },
});
