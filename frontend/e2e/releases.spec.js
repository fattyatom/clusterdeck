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

test("the other environment's releases offer no action", async ({ page, world }) => {
  const { group, columns, releases } = await twin(world);
  const recorded = (await world.activity()).env;
  await page.goto(`/#releases/${group.argo[0].application}`);
  const other = need(columns, (c) => c.env.id !== recorded && releases.some((r) => c.applications.includes(r.application)), "an environment another clusterdeck records");
  const list = region(page).getByRole("list", { name: `${other.env.label} releases` });
  await expect(list.getByRole("listitem").first()).toBeVisible();
  await expect(list.getByRole("button")).toHaveCount(0);
});

// open shows a release's rollback dialog, and the plan it must describe.
async function open(page, world, { r, offer }) {
  const plan = await world.get(`/api/releases/${r.id}/rollback`);
  await page.goto(`/#releases/${r.application}`);
  await entry(page, r).getByRole("button", { name: offer.kind === "restore" ? "Restore data…" : /^Roll back to / }).click();
  const title = offer.kind === "restore" ? "Restore data" : "Roll back";
  const d = dialog(page, title);
  await expect(d).toContainText(r.id);
  await expect(d).toContainText(plan.versions[0].name);
  return { d, plan, title, old: d.getByRole("radio", { name: /^From before this release/ }), keep: d.getByRole("radio", { name: /^Keep/ }), go: d.getByRole("button", { name: title, exact: true }) };
}

const sent = (page) => {
  const posts = [];
  page.on("request", (q) => q.method() === "POST" && posts.push({ path: new URL(q.url()).pathname, body: q.postDataJSON() }));
  return posts;
};

test("a rollback with its data says what is lost, and is merged once confirmed", async ({ page, world }) => {
  const { offered } = await world.offers();
  const subject = need(offered, ({ r, offer }) => offer.kind === "rollback" && world.allowed(offer.namespace) && r.backup?.state === "saved", "a rollback with a snapshot");
  const posts = sent(page);
  const { d, plan, go, old } = await open(page, world, subject);
  await expect(old).toBeChecked();
  await expect(d).toContainText("Everything saved after that is lost");
  await expect(d).toContainText("opens a pull request in git and merges it");
  await expect(go).toBeDisabled();
  await d.getByRole("textbox").fill(subject.r.app);
  await expect(go).toBeDisabled();
  await d.getByRole("textbox").fill(plan.confirm);
  await go.click();
  await expect(dialog(page, "Roll back")).toContainText("Merged pull request #");
  await expect(dialog(page, "Roll back")).toContainText(/https:\/\/\S+\/pull\/\d+/);
  expect(posts).toEqual([{ path: `/api/releases/${subject.r.id}/rollback`, body: { from: "", to: plan.versions[0].id, data: subject.r.backup.file, confirm: plan.confirm } }]);
  await dialog(page, "Roll back").getByRole("button", { name: "Close" }).last().click();
  await expect(async () => {
    const { releases } = await world.releases([subject.r.application]);
    expect(releases.find((r) => r.id === subject.r.id).events.at(-1)).toMatchObject({ state: "rollback-asked", actor: world.config.user });
  }).toPass();
});

test("a rollback can leave the data as it is", async ({ page, world }) => {
  const { offered } = await world.offers();
  const subject = need(offered, ({ r, offer }) => offer.kind === "rollback" && world.allowed(offer.namespace) && r.backup?.state === "saved", "a rollback with a snapshot");
  const posts = sent(page);
  const { d, plan, go, keep } = await open(page, world, subject);
  await keep.check();
  await expect(d.getByText(/is lost/)).toHaveCount(0);
  await expect(d).toContainText("Its data stays as it is now");
  await d.getByRole("textbox").fill(plan.confirm);
  await go.click();
  await expect(dialog(page, "Roll back")).toContainText("Merged pull request #");
  expect(posts[0].body).toMatchObject({ data: "" });
});

test("a rollback without a snapshot says why the data stays", async ({ page, world }) => {
  const { offered } = await world.offers();
  const subject = need(offered, ({ r, offer }) => offer.kind === "rollback" && world.allowed(offer.namespace) && r.backup?.state === "no-hook", "a rollback of an app without backup hooks");
  const { d, old, keep } = await open(page, world, subject);
  await expect(d).toContainText("Its data can't go back: this app takes no backup before a release.");
  await expect(old).toHaveCount(0);
  await expect(keep).toBeChecked();
});

test("Cancel sends nothing", async ({ page, world }) => {
  const { offered } = await world.offers();
  const posts = sent(page);
  const { d, plan } = await open(page, world, need(offered, ({ offer }) => world.allowed(offer.namespace), "a rollback"));
  await d.getByRole("textbox").fill(plan.confirm);
  await d.getByRole("button", { name: "Cancel" }).click();
  await expect(d).toBeHidden();
  expect(posts).toEqual([]);
});

test("the data of a release that was rolled back can be restored alone", async ({ page, world }) => {
  const { offered } = await world.offers();
  const subject = need(offered, ({ offer }) => offer.kind === "restore" && world.allowed(offer.namespace), "a reverted release with a snapshot");
  expect(subject.r.state).toBe("reverted");
  const posts = sent(page);
  const { d, plan, go } = await open(page, world, subject);
  await expect(d).toContainText("only bring back the data");
  await expect(d.getByText(/is lost/)).toBeVisible();
  await d.getByRole("textbox").fill(plan.confirm);
  await go.click();
  await expect(dialog(page, "Restore data")).toContainText("Merged pull request #");
  expect(posts[0].body).toEqual({ from: "", to: plan.versions[0].id, data: subject.r.backup.file, confirm: plan.confirm });
});

test("the dialog stays open and says it is working until the answer arrives", async ({ page, world }) => {
  const { offered } = await world.offers();
  const subject = need(offered, ({ offer }) => offer.kind === "rollback" && world.allowed(offer.namespace), "a rollback");
  let answerNow;
  const held = new Promise((resolve) => (answerNow = resolve));
  await page.route(`**/api/releases/${subject.r.id}/rollback`, async (route) => {
    if (route.request().method() === "POST") await held;
    await route.fallback();
  });
  const posts = sent(page);
  const { d, plan, go } = await open(page, world, subject);
  await d.getByRole("textbox").fill(plan.confirm);
  await go.click();
  await expect(d.getByRole("status")).toContainText("carries on if you leave this page");
  await expect(d.getByRole("button", { name: "Working…" })).toBeDisabled();
  await expect(d.getByRole("button", { name: "Cancel" })).toBeDisabled();
  await d.getByRole("textbox").press("Enter");
  answerNow();
  await expect(dialog(page, "Roll back")).toContainText("Merged pull request #");
  await expect(page.locator("#rollback-confirm")).toBeHidden();
  expect(posts).toHaveLength(1);
});

test("a rollback further back than Argo CD remembers is refused by the rollback service", async ({ page, world, allowApiErrors }) => {
  allowApiErrors();
  const { offered } = await world.offers();
  const synced = Object.fromEntries((await world.allRollouts()).map(({ r }) => [r.manager.application, r.manager.history.map((h) => h.revision)]));
  const subject = need(
    offered,
    ({ r, offer }) => offer.kind === "rollback" && world.allowed(offer.namespace) && synced[r.application]?.length && !synced[r.application].includes(offer.to),
    "a release whose earlier one is no longer in the Argo CD history",
  );
  const { d, plan, title, go } = await open(page, world, subject);
  await d.getByRole("textbox").fill(plan.confirm);
  await go.click();
  const refused = dialog(page, `${title} failed`);
  await expect(refused).toContainText("is not among the last versions Argo CD deployed");
  await expect(refused).toContainText("roll back further with a pull request of your own");
});

test("a rollback the server refuses says why", async ({ page, world, allowApiErrors }) => {
  allowApiErrors();
  const { offered } = await world.offers();
  const subject = need(offered, ({ offer }) => world.allowed(offer.namespace), "a rollback");
  await page.route(`**/api/releases/${subject.r.id}/rollback`, (route) => (route.request().method() === "POST" ? route.fulfill({ status: 400, json: { error: "the releases changed since you opened this; look again" } }) : route.fallback()));
  const { d, plan, title, go } = await open(page, world, subject);
  await d.getByRole("textbox").fill(plan.confirm);
  await go.click();
  await expect(dialog(page, `${title} failed`)).toContainText("changed since you opened this");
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
  for (const [state, words] of [["good", "checks passed"], ["failed", "checks failed"], ["unverifiable", "can't be verified"], ["verifying", "checking"], ["nothing", "nothing to check"], ["parked", "parked"], ["config-only", "config only"]]) {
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

test("a parked app's release says that nothing of it runs", async ({ page, world }) => {
  const r = need((await world.activity()).releases, (r) => r.check?.state === "parked", "a release of a parked app");
  await page.goto(`/#releases/${r.application}`);
  await entry(page, r).locator("summary").click();
  await expect(entry(page, r).getByRole("list", { name: "Checks" })).toContainText("every workload is scaled to zero or suspended");
});

test("a release of configuration alone says so, and does not look like a problem", async ({ page, world }) => {
  const r = need((await world.activity()).releases, (r) => r.check?.state === "config-only", "a release of configuration alone");
  await page.goto(`/#releases/${r.application}`);
  await expect(entry(page, r)).toContainText("applied · config only");
  await expect(entry(page, r)).not.toContainText("can't be verified");
  await expect(region(page)).toContainText('"Config only" means that it runs no program of its own');
});

test("a release that failed its checks is rolled back without anyone asking", async ({ page, world }) => {
  const auto = need(world.config.autoRollbackApps, (a) => !a.startsWith("docker/"), "an application that is rolled back automatically");
  const asked = (list) => list.releases.flatMap((r) => r.events.map((e) => ({ r, e }))).find(({ e }) => e.state === "rollback-asked" && e.actor === "clusterdeck");
  let found;
  await expect.poll(async () => (found = asked(await world.releases([auto]))) != null, { message: "clusterdeck rolls it back", timeout: 15000 }).toBe(true);
  await page.goto(`/#releases/${auto}`);
  await expect(region(page)).toContainText(`A release of ${auto} that fails is rolled back without asking`);
  await entry(page, found.r).locator("summary").click();
  const timeline = entry(page, found.r).getByRole("list", { name: "Timeline" });
  await expect(timeline).toContainText(`rollback asked for by clusterdeck`);
  await expect(timeline).toContainText(found.e.detail);
});

test("an application that is not listed does not say it is rolled back automatically", async ({ page, world }) => {
  const r = need((await world.activity()).releases, (r) => !world.config.autoRollbackApps.includes(r.application), "a release of an application only a person rolls back");
  await page.goto(`/#releases/${r.application}`);
  await expect(entry(page, r)).toBeVisible();
  await expect(region(page)).not.toContainText("without asking");
});
