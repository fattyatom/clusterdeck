// Every pod and Docker container in one list. What is listed and who may act
// comes from the server.
import { test, expect, answer, logsOf, need, esc } from "./fixtures.js";
import { containerHref, fmtBytes, fmtCores } from "../src/lib/format.js";

const rows = (page) => page.locator("main tbody tr");
const rowOf = (page, c) => page.getByRole("row", { name: new RegExp(`^${esc(c.namespace)}/${esc(c.name)} `) });
const restart = (row) => row.getByRole("button", { name: "Restart", exact: true });

test.beforeEach(async ({ page }) => {
  await page.goto("/#containers");
  await expect(rows(page).first()).toBeVisible();
});

test("every pod and Docker container is listed with its platform, state and images", async ({ page, world }) => {
  for (const platform of ["Kubernetes", "Docker"]) need(world.containers, (c) => c.platform === platform, `a container on ${platform}`);
  await expect(rows(page)).toHaveCount(world.containers.length);
  for (const c of world.containers) {
    const row = rowOf(page, c);
    await expect(row).toContainText(c.platform);
    await expect(row).toContainText(c.status.text);
    for (const image of c.images) await expect(row).toContainText(image);
  }
});

test("a container shows the CPU and memory it uses now, and a dash where that is unknown", async ({ page, world }) => {
  const known = need(world.containers, (c) => c.cpuUsageMilli != null && c.memUsageBytes != null, "a pod with usage");
  const unknown = need(world.containers, (c) => c.platform === "Docker", "a Docker container");
  await expect(rowOf(page, known).getByRole("cell").nth(3)).toHaveText(fmtCores(known.cpuUsageMilli));
  await expect(rowOf(page, known).getByRole("cell").nth(4)).toHaveText(fmtBytes(known.memUsageBytes));
  for (const i of [3, 4]) await expect(rowOf(page, unknown).getByRole("cell").nth(i)).toHaveText("–");
});

test("the list can be narrowed by trouble, platform and text together", async ({ page, world }) => {
  const trouble = world.containers.filter((c) => ["bad", "warn"].includes(c.status.tone));
  const docker = trouble.filter((c) => c.platform === "Docker");
  const c = need(docker, () => docker.length < trouble.length && trouble.length < world.containers.length, "trouble on both platforms");
  await page.getByRole("button", { name: `In trouble (${trouble.length})` }).click();
  await expect(rows(page)).toHaveCount(trouble.length);
  await page.getByRole("group", { name: "platform" }).getByRole("button", { name: "Docker" }).click();
  await expect(rows(page)).toHaveCount(docker.length);
  await page.getByRole("searchbox", { name: "Filter containers" }).fill(c.images[0]);
  await expect(rows(page)).toHaveCount(docker.filter((o) => o.images.join(" ").includes(c.images[0])).length);
  await expect(rowOf(page, c)).toBeVisible();
  await page.getByRole("searchbox", { name: "Filter containers" }).fill("no-such-container");
  await expect(page.getByText("No container matches the filter.")).toBeVisible();
});

test("Restart is offered exactly for the pods of an app where the user may act", async ({ page, world }) => {
  const may = (c) => c.platform === "Kubernetes" && !!c.owner && world.allowed(c.namespace);
  need(world.containers, may, "a pod that can be restarted");
  need(world.containers, (c) => c.owner && !may(c), "a pod outside the action namespaces");
  for (const c of world.containers) await expect(restart(rowOf(page, c)), c.name).toHaveCount(may(c) ? 1 : 0);
});

test("a pod is restarted after a question, and stays in the list", async ({ page, world }) => {
  const c = need(world.containers, (c) => c.owner && world.allowed(c.namespace) && c.containers.length, "a pod that can be restarted");
  await restart(rowOf(page, c)).click();
  const req = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith(`/api/pods/${c.namespace}/${c.name}/restart`));
  await answer(page, { title: "Restart pod", text: `Delete pod ${c.namespace}/${c.name}?`, button: "Restart pod" });
  expect((await (await req).response()).status()).toBe(200);
  await expect(page).toHaveURL(/#containers$/);
});

for (const platform of ["Kubernetes", "Docker"]) {
  test(`a click anywhere on the row of a container on ${platform} opens its page with its logs`, async ({ page, world }) => {
    const c = need(world.containers, (c) => c.platform === platform && c.owner, `a container of an app on ${platform}`);
    await expect(page.getByRole("button", { name: /^Logs/ })).toHaveCount(0);
    await rowOf(page, c).getByRole("cell").nth(2).click();
    await expect(page).toHaveURL(new RegExp(`${esc(containerHref(c.namespace, c.name))}$`));
    await expect(page.getByRole("heading", { level: 2, name: c.name, exact: true })).toBeVisible();
    await expect(logsOf(page).locator(".log-line").first()).toBeVisible();
  });
}

test("when doco-cd does not answer, the page says so and still lists the pods", async ({ page, world }) => {
  const pods = world.containers.filter((c) => c.platform === "Kubernetes");
  const notice = "Docker: the doco-cd API key lacks a permission";
  await page.route("**/api/containers", (route) => route.fulfill({ json: { containers: pods, notices: [notice] } }));
  await page.reload();
  await expect(page.locator(".callout.warn")).toHaveText(notice);
  await expect(rows(page)).toHaveCount(pods.length);
});
