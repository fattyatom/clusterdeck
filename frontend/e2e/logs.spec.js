// What Kubernetes itself has of a pod, on the page of its container.
import { test, expect, logsOf, need } from "./fixtures.js";
import { containerHref } from "../src/lib/format.js";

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
  await page.goto(`/${containerHref(app.namespace, pod.name, { logs: "pod" })}`);
  await expect(logsOf(page).locator(".log-line").first()).toBeVisible();
});

test("the page names the pod, and shows the lines of its container", async ({ page, world }) => {
  const { app, pod, lines } = await subject(world);
  await expect(page.getByRole("heading", { level: 2, name: pod.name, exact: true })).toBeVisible();
  await expect(page.locator("main")).toContainText(app.namespace);
  await expect(logsOf(page).locator(".log-msg").last()).toHaveText(lines.at(-1).text);
});

test("a severity chip filters lines server-side and can be cleared", async ({ page, world }) => {
  const { levels } = await subject(world);
  if (levels.length < 2) throw new Error(`e2e needs a pod log with two severities, got ${levels}. Change the demo's log lines.`);
  const [level, other] = levels;
  const d = logsOf(page);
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
  const d = logsOf(page);
  await d.getByRole("searchbox").fill(term);
  await expect(d.locator("mark", { hasText: term }).first()).toBeVisible();
  await d.getByRole("searchbox").fill("zz-never-logged-zz");
  await expect(d.getByText("No lines match these filters.")).toBeVisible();
});

test("the switch leads to the history and back, and the address keeps it", async ({ page }) => {
  const which = page.getByRole("group", { name: "Which logs" });
  await which.getByRole("button", { name: "History" }).click();
  await expect(logsOf(page).getByRole("group", { name: "Time range" })).toBeVisible();
  await expect(logsOf(page).getByLabel("Previous container")).toHaveCount(0);
  await page.goBack();
  await expect(logsOf(page).getByLabel("Previous container")).toBeVisible();
  await expect(which.getByRole("button", { name: "From the pod" })).toHaveAttribute("aria-pressed", "true");
});

const logRequest = (page, want) => page.waitForRequest((r) => r.url().includes("/logs?") && want(new URL(r.url()).searchParams));

test("time range, line count and previous container are asked of the server", async ({ page }) => {
  const d = logsOf(page);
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
  const d = logsOf(page);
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
  const d = logsOf(page);
  await d.getByRole("button", { name: "Refresh" }).click();
  await expect(d.locator(".log-msg")).toHaveText([text]);
  await expect(d.locator(".log-msg img, .log-msg b")).toHaveCount(0);
  await expect(page).not.toHaveTitle("owned");
});

test("Wrap turns long lines into one", async ({ page }) => {
  const d = logsOf(page);
  const pane = d.locator(".log-scroll");
  await expect(pane).not.toHaveClass(/nowrap/);
  await d.getByLabel("Wrap").uncheck();
  await expect(pane).toHaveClass(/nowrap/);
});
