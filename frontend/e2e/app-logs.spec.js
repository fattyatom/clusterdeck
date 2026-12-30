// The logs of a whole app, on either platform, as a part of its page.
import { test, expect, logsOf, need, esc } from "./fixtures.js";
import { appsHref } from "../src/lib/format.js";

const lines = (page) => page.locator(".found-lines .log-line");
const level = (page, name) => page.getByRole("group", { name: "level" }).getByRole("button", { name });
const search = (page) => page.getByRole("searchbox", { name: "Search the logs" });
const api = (env, group, query = "") => `/api/apps/${env.id}/${group.key}/logs?${query}`;
const on = (world, docker) => need(world.groups, ({ group }) => group.apps.every((a) => !!a.stack === docker), `an app on ${docker ? "Docker" : "Kubernetes"} only`);

for (const docker of [false, true]) {
  test(`an app on ${docker ? "Docker" : "Kubernetes"} opens the logs of all its containers`, async ({ page, world }) => {
    const { env, group } = on(world, docker);
    await page.goto(`/${appsHref(env.id, group.key)}`);
    await expect(page.getByRole("heading", { name: /^Logs/ })).toBeVisible();
    await expect(page.getByRole("link", { name: "Logs →" })).toHaveCount(0);
    const found = await world.get(api(env, group, "range=6h"));
    await expect(lines(page).first()).toContainText(found.lines[0].text);
    await expect(page.locator(".log-panel .chart svg path")).toHaveCount(2);
    await page.goto("/#overview");
    await page.goto(`/#logs/${env.id}/${group.key}?level=error`);
    await expect(page.getByRole("heading", { level: 2, name: group.key, exact: true }), "an old link still works").toBeVisible();
    await expect(level(page, "Errors")).toHaveAttribute("aria-pressed", "true");
  });
}

test("the level, the text and the time are asked of the server and kept in the address", async ({ page, world }) => {
  const { env, group } = on(world, false);
  await page.goto(`/${appsHref(env.id, group.key)}`);
  await level(page, "Errors").click();
  await expect(level(page, "Errors")).toHaveAttribute("aria-pressed", "true");
  await expect(page.locator(".found-lines .log-line:not(.lvl-error)")).toHaveCount(0);
  const { lines: errors } = await world.get(api(env, group, "range=6h&level=error"));
  const word = errors[0].text.split(" ").at(-1);
  await search(page).fill(word);
  await page.keyboard.press("Enter");
  await expect(page.locator("mark").first()).toHaveText(word);
  const req = page.waitForRequest((r) => ["range=1h", "level=error", `q=${word}`].every((p) => r.url().includes(p)));
  await logsOf(page).getByRole("group", { name: "Time range" }).getByRole("button", { name: "1h" }).click();
  await req;
  await page.reload();
  await expect(search(page)).toHaveValue(word);
  await expect(page.locator("mark").first()).toHaveText(word);
  await search(page).fill("never-logged-e2e");
  await page.keyboard.press("Enter");
  await expect(page.getByText("No lines match these filters.")).toBeVisible();
});

test("a line opens to its fields, and leads to what the app wrote around it", async ({ page, world }) => {
  const { env, group } = on(world, false);
  await page.goto(`/${appsHref(env.id, group.key, { level: "error" })}`);
  const { lines: [line] } = await world.get(api(env, group, "range=6h&level=error"));
  const first = lines(page).first().getByRole("button");
  await first.click();
  await expect(first).toHaveAttribute("aria-expanded", "true");
  const detail = page.locator(".log-detail");
  await expect(detail).toContainText(line.source);
  for (const [name, value] of Object.entries(line.fields)) {
    await expect(detail.getByRole("term").filter({ hasText: name })).toBeVisible();
    await expect(detail).toContainText(value);
  }
  await detail.getByRole("link", { name: "Lines around it →" }).click();
  await expect(level(page, "All lines")).toHaveAttribute("aria-pressed", "true");
  await expect(page.locator(".log-line.on")).toContainText(line.text);
  await logsOf(page).getByRole("button", { name: "Reset zoom" }).click();
  await expect(page.locator(".log-line.lvl-warn").first()).toBeVisible();
});

test("a graph line shows only its level, and a drag its time", async ({ page, world }) => {
  const { env, group } = on(world, false);
  await page.goto(`/${appsHref(env.id, group.key)}`);
  for (const name of ["Errors", "Warnings"]) {
    await logsOf(page).locator(".legend").getByRole("button", { name: new RegExp(`^${name}`) }).click();
    await expect(level(page, name)).toHaveAttribute("aria-pressed", "true");
  }
  const box = await logsOf(page).locator(".plot").boundingBox();
  await page.mouse.move(box.x + box.width * 0.2, box.y + 40);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width * 0.6, box.y + 40, { steps: 4 });
  await page.mouse.up();
  await expect(page).toHaveURL(/level=warn&from=\d+&to=\d+/);
  await expect(logsOf(page).getByRole("button", { name: "Reset zoom" })).toBeVisible();
});

test("logs that cannot be read say why, and more lines than fit are announced", async ({ page, world, allowApiErrors }) => {
  allowApiErrors();
  const { env, group } = on(world, false);
  await page.route("**/logs?**", (route) => route.fulfill({ status: 502, json: { error: "logs-away-e2e" } }));
  await page.goto(`/${appsHref(env.id, group.key)}`);
  await expect(page.getByText("logs-away-e2e").first()).toBeVisible();
  const found = await world.get(api(env, group));
  await page.unroute("**/logs?**");
  await page.route("**/logs?**", (route) => route.fulfill({ json: { ...found, more: true } }));
  await page.reload();
  await expect(page.getByText(`The newest ${found.lines.length} lines.`)).toBeVisible();
});

test("without a backend that keeps logs, an app's page says nothing of them", async ({ page, world }) => {
  const { env, group } = on(world, false);
  await page.route("**/api/config", (route) => route.fulfill({ json: { ...world.config, appLogs: false } }));
  await page.goto(`/${appsHref(env.id, group.key)}`);
  await expect(page.getByRole("heading", { level: 2, name: group.key, exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: /^Logs/ })).toHaveCount(0);
});

test("the text to find in the logs does not filter the list of apps", async ({ page, world }) => {
  const { env, group } = on(world, false);
  await page.goto(`/${appsHref(env.id, group.key, { find: "never-logged-e2e" })}`);
  await expect(search(page)).toHaveValue("never-logged-e2e");
  await expect(page.getByRole("searchbox", { name: "Filter apps" })).toHaveValue("");
  await expect(page.getByRole("complementary", { name: "Applications" }).getByRole("link")).not.toHaveCount(1);
  await expect(page.getByText("No apps match")).toHaveCount(0);
});

test("what could not be read is said above the lines", async ({ page, world }) => {
  const { env, group } = on(world, false);
  await page.route(`**${api(env, group, "**")}`, async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), notices: ["Docker: no answer"] } });
  });
  await page.goto(`/${appsHref(env.id, group.key)}`);
  await expect(page.getByText("Docker: no answer")).toBeVisible();
  await expect(lines(page).first()).toBeVisible();
});
