import { test, expect, dialog, need } from "./fixtures.js";
import { appPageHref } from "../src/lib/catalog.js";

// The subject: any pod, plus what its log actually contains, read from the API.
async function subject(world) {
  const app = need(world.apps, (a) => !a.stack && a.workloads.some((w) => w.pods.length), "an app with a running pod");
  const pod = app.workloads.find((w) => w.pods.length).pods[0];
  const container = pod.containers[0];
  const { lines } = await world.get(`/api/pods/${app.namespace}/${pod.name}/logs?container=${encodeURIComponent(container)}`);
  const levels = [...new Set(lines.map((l) => l.level).filter(Boolean))];
  return { app, pod, container, lines, levels };
}

test.beforeEach(async ({ page, world }) => {
  const { app, pod } = await subject(world);
  await page.goto(`/${appPageHref(app)}`);
  await page.getByRole("row", { name: new RegExp(`^${pod.name}\\b`) }).getByRole("button", { name: /^Logs/ }).first().click();
  await expect(dialog(page, "Logs").locator(".log-line").first()).toBeVisible();
});

test("the viewer names the pod and container and shows lines", async ({ page, world }) => {
  const { app, pod, container } = await subject(world);
  await expect(dialog(page, "Logs")).toContainText(`${app.namespace}/${pod.name} · ${container}`);
});

test("a severity chip filters lines server-side and can be cleared", async ({ page, world }) => {
  const { levels } = await subject(world);
  if (levels.length < 2) throw new Error(`e2e needs a pod log with two severities, got ${levels}. Change the demo's log lines.`);
  const [level, other] = levels;
  const d = dialog(page, "Logs");
  const chip = d.getByRole("group", { name: "Severity" }).getByRole("button", { name: new RegExp(`^${level}`, "i") });
  const req = page.waitForRequest((r) => r.url().includes("/logs?") && r.url().includes(`level=${level}`));
  await chip.click();
  await req;
  await expect(chip).toHaveAttribute("aria-pressed", "true");
  await expect(d.locator(`.log-line:not(.lvl-${level})`)).toHaveCount(0);
  await d.getByRole("button", { name: "All severities" }).click();
  await expect(d.locator(`.log-line.lvl-${other}`).first()).toBeVisible();
});

test("search highlights matches and says when nothing matches", async ({ page, world }) => {
  const { lines } = await subject(world);
  const term = need(lines, (l) => l.text.trim().length >= 6, "a log line with text").text.trim().slice(0, 6);
  const d = dialog(page, "Logs");
  await d.getByRole("searchbox").fill(term);
  await expect(d.locator("mark", { hasText: term }).first()).toBeVisible();
  await d.getByRole("searchbox").fill("zz-never-logged-zz");
  await expect(d.getByText("No lines match these filters.")).toBeVisible();
});

test("Close dismisses the viewer", async ({ page }) => {
  const d = dialog(page, "Logs");
  await d.locator("footer").getByRole("button", { name: "Close" }).click();
  await expect(d).toBeHidden();
});

const logRequest = (page, want) => page.waitForRequest((r) => r.url().includes("/logs?") && want(new URL(r.url()).searchParams));

test("time range, line count and previous container are asked of the server", async ({ page }) => {
  const d = dialog(page, "Logs");
  let req = logRequest(page, (q) => !q.has("since") && !q.has("until"));
  await d.getByLabel("Time").selectOption("all");
  await req;
  req = logRequest(page, (q) => q.get("tail") === "200");
  await d.getByLabel("Lines").selectOption("200");
  await req;
  await expect(d.locator(".log-line")).toHaveCount(200);
  req = logRequest(page, (q) => q.get("previous") === "true");
  await d.getByLabel("Previous container").check();
  await req;
});

test("a container that cannot be read says why, and Refresh tries again", async ({ page, allowApiErrors }) => {
  allowApiErrors();
  const d = dialog(page, "Logs");
  await page.route("**/logs?**", (route) => route.fulfill({ status: 404, json: { error: "container-gone-e2e" } }));
  await d.getByRole("button", { name: "Refresh" }).click();
  await expect(d.getByText("container-gone-e2e")).toBeVisible();
  await page.unroute("**/logs?**");
  await d.getByRole("button", { name: "Refresh" }).click();
  await expect(d.getByText("container-gone-e2e")).toHaveCount(0);
});

test("markup in a log line is shown as text", async ({ page }) => {
  const text = `<img src=x onerror="document.title='owned'"><b>bold</b>`;
  await page.route("**/logs?**", (route) =>
    route.fulfill({ json: { lines: [{ time: new Date().toISOString(), level: "info", text }], counts: { info: 1 }, scanned: 1, matched: 1, truncated: false } }));
  const d = dialog(page, "Logs");
  await d.getByRole("button", { name: "Refresh" }).click();
  await expect(d.locator(".log-msg")).toHaveText([text]);
  await expect(d.locator(".log-msg img, .log-msg b")).toHaveCount(0);
  await expect(page).not.toHaveTitle("owned");
});

test("Wrap turns long lines into one", async ({ page }) => {
  const d = dialog(page, "Logs");
  const pane = d.locator(".log-scroll");
  await expect(pane).not.toHaveClass(/nowrap/);
  await d.getByLabel("Wrap").uncheck();
  await expect(pane).toHaveClass(/nowrap/);
});
