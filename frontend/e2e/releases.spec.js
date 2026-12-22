import { test, expect, answer, dialog, need } from "./fixtures.js";
import { appsHref } from "../src/lib/format.js";

const region = (page) => page.getByRole("region", { name: "Releases" });
const entry = (page, r) => region(page).getByRole("listitem", { name: r.id, exact: true });

// An application that runs in two environments, with the releases of each.
async function twin(world) {
  const { env, group } = need(
    world.groups,
    ({ env, group }) => group.argo.length && world.groups.some((o) => o.env !== env && o.group.key === group.key && o.group.argo.length),
    "an app with an Argo CD application in two environments",
  );
  const columns = world.groups.filter((o) => o.group.key === group.key).map((o) => ({ env: o.env, applications: o.group.argo.map((s) => s.application) }));
  const { releases } = await world.releases(columns.flatMap((c) => c.applications));
  return { env, group, columns, releases };
}

test("both environments' releases are listed side by side", async ({ page, world }) => {
  const { group, columns, releases } = await twin(world);
  await page.goto(`/#releases/${group.argo[0].application}`);
  for (const c of columns) {
    const mine = releases.filter((r) => c.applications.includes(r.application));
    need(mine, () => true, `a release of ${group.key} in ${c.env.label}`);
    const list = region(page).getByRole("list", { name: `${c.env.label} releases` });
    for (const r of mine) await expect(list.getByRole("listitem", { name: r.id, exact: true })).toContainText(r.state);
    const running = mine.find((r) => r.state === "applied" || r.state === "failed");
    await expect(list.getByText("current", { exact: true })).toHaveCount(running ? 1 : 0);
    if (running) await expect(entry(page, running).getByText("current", { exact: true })).toBeVisible();
  }
});

test("a release opens its timeline and names its merge", async ({ page, world }) => {
  const { group, releases } = await twin(world);
  const r = need(releases, (r) => r.merged?.pr && r.events.length > 2, "a release from a pull request with a timeline");
  await page.goto(`/#releases/${group.argo[0].application}`);
  await expect(entry(page, r).getByRole("link", { name: `#${r.merged.pr}`, exact: true })).toHaveAttribute("href", r.merged.url);
  const timeline = entry(page, r).getByRole("list", { name: "Timeline" });
  await expect(timeline).toBeHidden();
  await entry(page, r).locator("summary").click();
  await expect(timeline.getByRole("listitem")).toHaveCount(r.events.length);
  await expect(timeline).toContainText(`by ${r.merged.by}`);
});

test("an application the Apps tab does not list still shows its releases", async ({ page, world }) => {
  const known = new Set(world.apps.flatMap((a) => a.argo.map((s) => s.application)));
  const r = need((await world.activity()).releases, (r) => !known.has(r.application), "a release of an application without workloads");
  await page.goto(`/#releases/${r.application}`);
  await expect(entry(page, r)).toContainText(r.message || r.state);
});

test("releases offer no action", async ({ page, world }) => {
  const { group } = await twin(world);
  await page.goto(`/#releases/${group.argo[0].application}`);
  await expect(region(page).getByRole("listitem").first()).toBeVisible();
  await expect(region(page).getByRole("button")).toHaveCount(0);
});

test("a link to one app's rollouts shows the application's releases", async ({ page, world }) => {
  const { group } = await twin(world);
  const app = group.apps[0];
  await page.goto(`/#rollouts/${app.namespace}/${app.name}`);
  await expect(region(page).getByRole("listitem").first()).toBeVisible();
});

test("a deploy asked for here shows in the timeline", async ({ page, world }) => {
  const { env, group } = need(
    world.groups,
    ({ group: g }) => g.argo.length === 1 && g.namespaces.every(world.allowed) && world.config.releases && g.namespaces.every((n) => /-testing$/.test(n)),
    "an app with an Argo CD application in the environment this server records",
  );
  await page.goto(`/${appsHref(env.id, group.key)}`);
  await page.getByRole("button", { name: "Deploy (sync)" }).click();
  await answer(page, { title: "Deploy", text: group.argo[0].application, button: "Sync now" });
  await dialog(page, "Deploy").getByRole("button", { name: "Close" }).last().click();
  await expect(async () => {
    const { releases } = await world.releases([group.argo[0].application]);
    expect(releases[0].events.at(-1)).toMatchObject({ state: "synced-again", actor: world.config.user });
  }).toPass();
  await page.getByRole("link", { name: "Releases →" }).click();
  const latest = region(page).getByRole("list", { name: `${env.label} releases` }).getByRole("listitem").first();
  await latest.locator("summary").click();
  await expect(latest.getByRole("list", { name: "Timeline" })).toContainText(`synced again by ${world.config.user}`);
});

test("a release shows how its health checks stand, and why", async ({ page, world }) => {
  const { releases } = await world.activity();
  for (const [state, words] of [["good", "checks passed"], ["failed", "checks failed"], ["unverifiable", "can't be verified"], ["verifying", "checking"]]) {
    const r = need(releases, (r) => r.state === "applied" && r.check?.state === state && r.check.signals?.length, `an applied release whose check is ${state}`);
    await page.goto(`/#releases/${r.application}`);
    await expect(entry(page, r)).toContainText(`applied · ${words}`);
    for (const reason of r.check.reasons ?? []) await expect(entry(page, r)).toContainText(reason);
    const checks = entry(page, r).getByRole("list", { name: "Checks" });
    await expect(checks).toBeHidden();
    await entry(page, r).locator("summary").click();
    for (const s of r.check.signals) await expect(checks).toContainText(s.detail);
  }
});
