// Lists are sorted by a click on a column, and the choice is in the address.
import { test, expect, need } from "./fixtures.js";
import { appsHref } from "../src/lib/format.js";

const column = (scope, name) => scope.getByRole("columnheader", { name, exact: true });
const table = (page, name) => page.getByRole("table").filter({ has: column(page, name) });
const cells = (list, name) =>
  list.evaluate((t, name) => {
    const at = [...t.tHead.rows[0].cells].findIndex((c) => c.innerText.startsWith(name));
    return [...t.tBodies[0].rows].map((r) => r.cells[at].innerText);
  }, name);

test("a click sorts a list up, then down, then back to its own order", async ({ page, world }) => {
  const pods = world.containers.filter((c) => c.platform === "Kubernetes");
  need(pods, (p) => p.restarts > 9, "a pod with a two-digit number of restarts");
  await page.goto("/#containers?platform=Kubernetes");
  const list = table(page, "Restarts");
  const restarts = column(list, "Restarts");
  const own = pods.map((p) => p.restarts);
  const up = own.toSorted((a, b) => a - b);
  const shown = () => cells(list, "Restarts").then((v) => v.map(Number));
  await expect.poll(shown).toEqual(own);

  await restarts.getByRole("button").click();
  await expect.poll(shown).toEqual(up);
  await expect(restarts).toHaveAttribute("aria-sort", "ascending");
  await expect(page).toHaveURL(/#containers\?platform=Kubernetes&sort-containers=restarts$/);

  await restarts.getByRole("button").click();
  await expect.poll(shown).toEqual(up.toReversed());
  await expect(restarts).toHaveAttribute("aria-sort", "descending");

  await restarts.getByRole("button").click();
  await expect.poll(shown).toEqual(own);
  await expect(restarts).not.toHaveAttribute("aria-sort");
  await expect(page).toHaveURL(/#containers\?platform=Kubernetes$/);
});

test("a sorted list can be linked to, stays sorted when it refreshes, and back undoes a click", async ({ page, world }) => {
  need(world.containers, () => true, "a container");
  await page.clock.install();
  await page.goto("/#containers?sort-containers=-restarts");
  const list = table(page, "Restarts");
  await expect(column(list, "Restarts")).toHaveAttribute("aria-sort", "descending");
  const before = await cells(list, "Container");
  const refreshed = page.waitForResponse("**/api/containers");
  await page.clock.runFor(11_000);
  await refreshed;
  expect(await cells(list, "Container")).toEqual(before);
  await column(list, "Container").getByRole("button").click();
  await expect(column(list, "Container")).toHaveAttribute("aria-sort", "ascending");
  await page.goBack();
  await expect.poll(() => cells(list, "Container")).toEqual(before);
});

test("each list of a page is sorted on its own", async ({ page, world }) => {
  const { env, group } = need(world.groups, ({ group: g }) => g.jobs?.length && g.pods, "an app with a pod and a job");
  await page.goto(`/${appsHref(env.id, group.key)}?sort-containers=-container&sort-tasks=health`);
  await expect(column(table(page, "Node").first(), "Container")).toHaveAttribute("aria-sort", "descending");
  await expect(column(table(page, "Health").last(), "Health")).toHaveAttribute("aria-sort", "ascending");
  await expect(table(page, "Node").first().locator("[aria-sort]")).toHaveCount(1);
});

test("sorting by health puts trouble first", async ({ page, world }) => {
  const bad = world.tasks.filter((t) => t.status.tone === "bad").map((t) => t.status.text);
  need(bad, () => true, "a failed task");
  need(world.tasks, (t) => t.status.tone === "good", "a task that is fine");
  await page.goto("/#tasks?sort-tasks=health");
  await expect.poll(async () => (await cells(table(page, "Health"), "Health"))[0]).toBe(bad[0]);
});

for (const [name, address, title, sorted] of [
  ["Activity", "/#activity?sort-activity=-when", "Detail", "When"],
  ["Overview's warnings", "/#overview?sort-warnings=object", "Message", "Object"],
  ["Docker's runs", "/#docker?sort-runs=status", "Trigger", "Status"],
]) {
  test(`${name} can be sorted`, async ({ page }) => {
    await page.goto(address);
    await expect(column(table(page, title), sorted)).toHaveAttribute("aria-sort", address.includes("=-") ? "descending" : "ascending");
  });
}

test("the pods of an app are sorted in every workload, and its jobs apart from them", async ({ page, world }) => {
  const { env, group } = need(world.groups, ({ group: g }) => g.jobs?.length && g.apps.some((a) => a.workloads.some((w) => w.pods.length > 1)), "an app with several pods and a backup job");
  const w = group.apps.flatMap((a) => a.workloads).find((w) => w.pods.length > 1);
  await page.goto(`/${appsHref(env.id, group.key)}?sort-containers=-container`);
  const list = table(page, "Node").filter({ hasText: w.pods[0].name });
  await expect.poll(() => cells(list, "Container")).toEqual(w.pods.map((p) => p.name).sort().reverse());
  for (const t of await table(page, "Node").all()) await expect(column(t, "Container")).toHaveAttribute("aria-sort", "descending");
  await expect(table(page, "Health").locator("[aria-sort]")).toHaveCount(0);
});
