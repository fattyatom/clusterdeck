// End-to-end tests: the real built UI against hack/demo (a fake cluster that
// runs the real server code). One demo process serves three ports: one with
// actions on, one read-only, one with actions on for a view-only user. See .claude/skills/e2e/SKILL.md.
import { defineConfig, devices } from "@playwright/test";

const port = Number(process.env.E2E_PORT || 18099);
const readonlyPort = port + 1;
const viewonlyPort = port + 2;
const ci = !!process.env.CI;

export default defineConfig({
  testDir: "./e2e",
  // The demo cluster is shared and actions mutate it, so specs run one at a time.
  fullyParallel: false,
  workers: 1,
  forbidOnly: ci,
  retries: 0, // a flaky test is a bug to fix, not to retry away
  timeout: 20_000,
  expect: { timeout: 5_000 },
  reporter: ci ? [["list"], ["html", { open: "never" }]] : [["list"]],
  use: {
    ...devices["Desktop Chrome"],
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
  },
  projects: [
    { name: "actions", testIgnore: /readonly\.spec\.js/, use: { baseURL: `http://127.0.0.1:${port}` } },
    { name: "readonly", testMatch: /readonly\.spec\.js/, use: { baseURL: `http://127.0.0.1:${readonlyPort}` } },
    { name: "viewonly", testMatch: /readonly\.spec\.js/, use: { baseURL: `http://127.0.0.1:${viewonlyPort}` } },
  ],
  webServer: {
    command: "npm run build --silent && go run ../hack/demo",
    env: { LISTEN_ADDR: `127.0.0.1:${port}`, READONLY_LISTEN_ADDR: `127.0.0.1:${readonlyPort}`, VIEWONLY_LISTEN_ADDR: `127.0.0.1:${viewonlyPort}` },
    url: `http://127.0.0.1:${readonlyPort}/healthz`,
    reuseExistingServer: false,
    timeout: 180_000,
    stdout: "ignore",
    stderr: "pipe",
  },
});
