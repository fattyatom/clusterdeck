// CPU and memory over time, on the page of an app and of a container.
import { test, expect, logsOf, need, esc } from "./fixtures.js";
import { appsHref, containerHref } from "../src/lib/format.js";

const usage = (page) => page.getByRole("region", { name: "CPU and memory" });
const pods = (group) => group.apps.flatMap((a) => a.workloads.flatMap((w) => w.pods.map((p) => ({ ...p, namespace: a.namespace }))));
const on = (world, docker) => need(world.groups, ({ group }) => group.apps.every((a) => !!a.stack === docker) && pods(group).length > 1, `an app on ${docker ? "Docker" : "Kubernetes"} with two containers`);

for (const docker of [false, true]) {
  test(`an app on ${docker ? "Docker" : "Kubernetes"} has a line for each container, which opens it`, async ({ page, world }) => {
    const { env, group } = on(world, docker);
    await page.goto(`/${appsHref(env.id, group.key)}`);
    await expect(usage(page).locator(".plot")).toHaveCount(2);
    const { cpu } = await world.get(`/api/apps/${env.id}/${group.key}/usage?range=6h`);
    await expect(usage(page).locator("svg path")).toHaveCount(2 * cpu.length);
    const pod = need(pods(group), (p) => cpu.some((s) => s.label === p.name), "a container with usage");
    await usage(page).locator(".legend").first().getByRole("button", { name: new RegExp(`^${esc(pod.name)} `) }).click();
    await expect(page).toHaveURL(new RegExp(`${esc(containerHref(pod.namespace, pod.name))}$`));
    await expect(page.getByRole("heading", { level: 2, name: pod.name, exact: true })).toBeVisible();
    await expect(usage(page).locator("svg path"), "only its own lines").toHaveCount(2);
  });
}

test("a part of the time dragged over in a graph is the time of the logs too", async ({ page, world }) => {
  const { env, group } = on(world, false);
  await page.goto(`/${appsHref(env.id, group.key)}`);
  await expect(logsOf(page).locator(".log-line").first()).toBeVisible();
  await usage(page).locator(".plot").first().hover();
  const box = await usage(page).locator(".plot").first().boundingBox();
  const asked = page.waitForRequest((r) => /\/logs\?from=\d+&to=\d+/.test(r.url()));
  await page.mouse.move(box.x + box.width * 0.2, box.y + 40);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width * 0.6, box.y + 40, { steps: 4 });
  await page.mouse.up();
  await asked;
  await expect(page).toHaveURL(/from=\d+&to=\d+/);
  await expect(logsOf(page).getByRole("button", { name: "Reset zoom" })).toBeVisible();
});

test("usage that cannot be read says why, and a backend without it has no graphs", async ({ page, world, allowApiErrors }) => {
  allowApiErrors();
  const { env, group } = on(world, false);
  await page.route("**/usage?**", (route) => route.fulfill({ status: 502, json: { error: "usage-away-e2e" } }));
  await page.goto(`/${appsHref(env.id, group.key)}`);
  await expect(usage(page)).toContainText("usage-away-e2e");
  await page.route("**/api/config", (route) => route.fulfill({ json: { ...world.config, usage: false } }));
  await page.reload();
  await expect(logsOf(page).locator(".log-line").first()).toBeVisible();
  await expect(usage(page)).toHaveCount(0);
});
