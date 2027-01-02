import { test, expect, need, dialog, esc } from "./fixtures.js";
import { appPageHref } from "../src/lib/catalog.js";

const row = (page, name) => page.getByRole("row", { name, exact: true });

// rollable are the Docker apps this user may roll back.
const rollable = (world) => world.stacks.filter((a) => a.stack.canRollBack);

test("a Docker app has a page like any other, with its health, commit and services", async ({ page, world }) => {
  for (const h of ["healthy", "progressing", "degraded"]) need(world.stacks, (a) => a.stack.status.text === h, `a ${h} Docker app`);
  for (const a of world.stacks) {
    await page.goto(`/${appPageHref(a)}`);
    const r = row(page, a.namespace);
    await expect(r).toContainText(a.stack.revision.slice(0, 7));
    await expect(r.getByText(a.stack.status.text, { exact: true })).toBeVisible();
    for (const w of a.workloads) {
      const box = page.locator(".wl", { has: page.getByText(`service/${w.name}`, { exact: true }) });
      await expect(box).toContainText(w.images[0]);
      for (const p of w.pods) await expect(box.getByRole("row", { name: new RegExp(`^${p.name} ${esc(p.status.text)} –`) })).toBeVisible();
    }
  }
});

test("a Docker app says who deploys it, and offers no restart", async ({ page, world }) => {
  const { group } = need(world.groups, ({ group: g }) => g.apps.every((a) => a.stack) && g.jobs.length, "an app that runs only on Docker, with a scheduled job");
  await page.goto(`/${appPageHref(group.apps[0])}`);
  await expect(page.getByText("doco-cd deploys this app from git.")).toBeVisible();
  await expect(page.getByText("Not managed by Argo CD")).toHaveCount(0);
  await expect(page.getByRole("button", { name: /^(Restart(?!s$)|Rolling restart|Deploy)/ })).toHaveCount(0);
  await expect(page.getByRole("row", { name: new RegExp(`${group.jobs[0].name}\\b`) }).first()).toBeVisible();
});

test("a Docker app without a scheduled job says so", async ({ page, world }) => {
  const { group } = need(world.groups, ({ group: g }) => g.apps.every((a) => a.stack), "an app that runs only on Docker");
  await page.route("**/api/apps", (route) => route.fulfill({ json: world.appsWith((g) => ({ ...g, jobs: [] })) }));
  await page.goto(`/${appPageHref(group.apps[0])}`);
  await expect(page.getByText(`No scheduled job in ${group.namespaces.join(", ")}.`)).toBeVisible();
});

test("an app that runs fine but failed to deploy says so", async ({ page, world }) => {
  const a = need(world.stacks, (a) => a.stack.failed && a.stack.status.text === "healthy", "a healthy Docker app whose last deployment failed");
  const fine = need(world.stacks, (a) => !a.stack.failed, "a Docker app whose last deployment worked");
  await page.goto(`/${appPageHref(a)}`);
  await expect(row(page, a.namespace)).toContainText("Last deployment failed");
  await expect(row(page, a.namespace)).toContainText(a.stack.failed.text);
  await page.goto(`/${appPageHref(fine)}`);
  await expect(row(page, fine.namespace)).not.toContainText("Last deployment failed");
});

test("a Docker app shows how the checks of its version stand, and why", async ({ page, world }) => {
  for (const words of ["checks passed", "checks failed", "checking"]) {
    const a = need(world.stacks, (a) => a.stack.check?.status.text === words, `a Docker app whose version says ${words}`);
    await page.goto(`/${appPageHref(a)}`);
    const r = row(page, a.namespace);
    await expect(r.locator("summary")).toContainText(words);
    if (a.stack.check.text) await expect(r.locator("summary")).toContainText(a.stack.check.text);
    const checks = r.getByRole("list", { name: "Checks" });
    await expect(checks).toBeHidden();
    await r.locator("summary").click();
    for (const s of a.stack.check.signals) await expect(checks).toContainText(s.detail);
  }
  const old = need(world.stacks, (a) => !a.stack.check, "a Docker app that was not watched");
  await page.goto(`/${appPageHref(old)}`);
  await expect(row(page, old.namespace)).toBeVisible();
  await expect(row(page, old.namespace).locator("summary")).toHaveCount(0);
});

test("apps doco-cd refuses are a notice beside the cluster's apps", async ({ page, world }) => {
  const notice = "Docker: Apps: the doco-cd API key lacks a permission";
  const g = need(world.defaultEnv.groups, (g) => g.apps.every((a) => !a.stack), "an app of the cluster");
  await page.route("**/api/apps", (route) => route.fulfill({ json: { ...world.appsWith((g) => g), notices: [notice] } }));
  await page.goto("/#apps");
  await expect(page.locator(".callout.warn")).toHaveText(notice);
  await expect(page.locator(".app-tile", { hasText: g.key }).first()).toBeVisible();
});

const planOf = (world, a) => world.get(`/api/docker/${a.namespace}/rollback`);

// choosable are the versions a plan offers, without the choice to stay.
const choosable = (plan) => plan.versions.filter((v) => v.id);

// restores says whether the data of an app can go back.
const restores = (plan) => plan.versions.some((v) => v.data.some((d) => d.id));

// open shows the rollback dialog of an app, and the plan it must show.
async function open(page, world, wanted = () => true) {
  const plans = await Promise.all(rollable(world).map(async (a) => ({ a, plan: await planOf(world, a) })));
  const { a, plan } = need(plans, ({ plan }) => wanted(plan), "a Docker app that can be rolled back");
  await page.goto(`/${appPageHref(a)}`);
  await row(page, a.namespace).getByRole("button", { name: "Roll back…" }).click();
  const d = dialog(page, "Roll back");
  await expect(d.getByRole("group", { name: "Go back to" }).getByRole("radio")).toHaveCount(plan.versions.length);
  return {
    a,
    plan,
    d,
    go: d.getByRole("button", { name: "Roll back", exact: true }),
    confirm: () => d.getByLabel(/to confirm$/).fill(plan.confirm),
    choice: (v) => d.getByRole("radio", { name: new RegExp(`^${esc(v.name)}`) }),
    data: d.getByRole("group", { name: "Data" }).getByRole("radio"),
    keep: d.getByRole("radio", { name: /^Keep/ }),
    before: d.getByRole("radio", { name: /^From just before this version was updated/ }),
    backup: d.getByRole("radio", { name: /^Backup, / }),
  };
}

// asked confirms the dialog, and returns what it sent.
async function asked(page, { d, go, confirm }, answer = "Merged pull request #") {
  await confirm();
  const sent = page.waitForRequest((r) => r.method() === "POST");
  await go.click();
  const body = (await sent).postDataJSON();
  await expect(d).toContainText(answer);
  return body;
}

test("a Docker app goes back to a version once confirmed, and is merged", async ({ page, world }) => {
  const it = await open(page, world, (p) => !restores(p));
  const { a, plan, d, go, choice, data, keep } = it;
  const v = need(choosable(plan), (v) => !v.blocked && v.merge.includes("merges it right away"), "a version that can be gone back to");
  await expect(d).toContainText(v.title);
  await expect(d).toContainText(v.images[0]);
  await choice(v).check();
  await expect(data, "an app without a restore step has no other data").toHaveCount(1);
  await expect(keep).toBeChecked();
  await expect(d).toContainText("Its data stays as it is now");
  await expect(go).toBeDisabled();
  await d.getByLabel(/to confirm$/).fill("something else");
  await expect(go).toBeDisabled();
  expect(await asked(page, it)).toEqual({ from: plan.from, to: v.id, data: "", confirm: a.namespace });
  await expect(d).toContainText(/https:\/\/\S+\/pull\/\d+/);
});

test("a rollback brings back the data the version had, unless told otherwise", async ({ page, world }) => {
  const it = await open(page, world, restores);
  const { a, plan, d, choice, keep, before } = it;
  const v = need(choosable(plan), (v) => v.data.some((d) => d.id === "before-update") && !v.blocked, "a version whose data was copied before it was updated");
  await choice(v).check();
  await expect(before).toBeChecked();
  await expect(d).toContainText("Everything saved after that is lost");
  expect(await asked(page, it)).toEqual({ from: plan.from, to: v.id, data: "before-update", confirm: a.namespace });
  await d.getByRole("button", { name: "Close" }).last().click();
  await row(page, a.namespace).getByRole("button", { name: "Roll back…" }).click();
  await choice(v).check();
  await keep.check();
  await expect(d).toContainText("Its data stays as it is now");
});

test("every backup shows the version it is from, and one that is too new warns", async ({ page, world }) => {
  const { plan, d, choice, keep, before, backup } = await open(page, world, restores);
  const v = need(choosable(plan), (v) => v.data.some((d) => d.warnings.length > 1), "a version with a backup from a newer one");
  await choice(v).check();
  for (const c of v.data.filter((c) => c.version)) await expect(d.getByRole("radio", { name: new RegExp(`${esc(c.version)}$`) }).first()).toBeVisible();
  const warning = d.getByText("may not be able to read it");
  await backup.first().check();
  await expect(warning).toBeVisible();
  for (const other of [backup.last(), before, keep]) {
    await other.check();
    await expect(warning).toHaveCount(0);
  }
});

test("a Docker app goes back together with a backup of its data", async ({ page, world }) => {
  const it = await open(page, world, restores);
  const { a, plan, d, choice, keep, backup } = it;
  const v = need(choosable(plan), (v) => v.data.filter((c) => c.id).length > 2 && !v.blocked, "a version with more than one backup to go back to");
  await choice(v).check();
  await keep.check();
  await expect(d).toContainText("Its data stays as it is now");
  await backup.nth(1).check();
  await expect(d).toContainText("Everything saved after that is lost");
  await expect(d).not.toContainText("Its data stays as it is now");
  expect(await asked(page, it)).toEqual({ from: plan.from, to: v.id, data: v.data.filter((c) => c.name === "Backup")[1].id, confirm: a.namespace });
});

test("only the data of a Docker app goes back, once a backup is chosen", async ({ page, world }) => {
  const it = await open(page, world, restores);
  const { a, plan, d, go, confirm, before, keep, backup } = it;
  await d.getByRole("radio", { name: /^Stay on the current version/ }).check();
  await expect(before.or(keep)).toHaveCount(0);
  await confirm();
  await expect(go).toBeDisabled();
  await expect(d).toContainText("Pick what to go back to");
  await backup.first().check();
  expect(await asked(page, it)).toEqual({ from: plan.from, to: "", data: plan.versions[0].data[0].id, confirm: a.namespace });
});

test("a version from before backups could be restored keeps the data", async ({ page, world }) => {
  const it = await open(page, world, restores);
  const { plan, d, choice, data, keep, backup } = it;
  const v = need(choosable(plan), (v) => v.dataNote && !v.blocked, "a version that cannot restore data");
  await backup.first().check();
  await choice(v).check();
  await expect(data).toHaveCount(1);
  await expect(keep).toBeChecked();
  await expect(d).toContainText("That version can't restore a backup");
  expect((await asked(page, it, "Opened pull request #")).data).toBe("");
});

test("a version whose settings changed is left for a person to merge", async ({ page, world }) => {
  const { plan, d, go, confirm, choice } = await open(page, world);
  const v = need(choosable(plan), (v) => v.merge.includes("leaves it for you to merge"), "a version that needs a look");
  await choice(v).check();
  await expect(d).toContainText(v.merge);
  await confirm();
  await go.click();
  await expect(d).toContainText("is not merged");
});

test("a version out of reach cannot be chosen, and says why", async ({ page, world }) => {
  const { plan, d, choice } = await open(page, world);
  const v = need(choosable(plan), (v) => v.blocked, "a version that cannot be gone back to");
  await expect(choice(v)).toBeDisabled();
  await expect(d).toContainText(v.note);
});

test("only apps the server names have a rollback", async ({ page, world }) => {
  const other = need(world.stacks, (a) => !a.stack.canRollBack, "a Docker app that cannot be rolled back");
  await page.goto(`/${appPageHref(other)}`);
  await expect(row(page, other.namespace)).toBeVisible();
  await expect(row(page, other.namespace).getByRole("button")).toHaveCount(0);
});

test("an app with nothing to go back to, or that can't be read, says so", async ({ page, world, allowApiErrors }) => {
  allowApiErrors();
  const a = need(rollable(world), () => true, "a Docker app that can be rolled back");
  const ask = () => row(page, a.namespace).getByRole("button", { name: "Roll back…" }).click();
  const d = dialog(page, "Roll back");
  await page.route("**/rollback", (route) => route.fulfill({ json: { title: "Roll back", from: "abc1234", confirm: a.namespace, versions: [], note: "There is no earlier version." } }));
  await page.goto(`/${appPageHref(a)}`);
  await ask();
  await expect(d).toContainText("There is no earlier version");
  await expect(d.getByRole("button", { name: "Roll back", exact: true })).toBeDisabled();
  await d.getByRole("button", { name: "Cancel" }).click();
  await page.route("**/rollback", (route) => route.fulfill({ status: 500, json: { error: "github: HTTP 502" } }));
  await ask();
  await expect(d).toContainText("github: HTTP 502");
  await expect(d.getByRole("button", { name: "Roll back", exact: true })).toBeDisabled();
});

test("an app that is rolled back automatically says so, and what was last done", async ({ page, world }) => {
  const quiet = need(world.stacks, (a) => a.stack.auto && !a.stack.auto.at, "an automatic Docker app nothing was done about");
  const noted = need(world.stacks, (a) => a.stack.auto?.at, "an automatic Docker app with a note");
  const manual = need(world.stacks, (a) => !a.stack.auto, "a Docker app only a person rolls back");
  await page.goto(`/${appPageHref(quiet)}`);
  await expect(row(page, quiet.namespace)).toContainText("Rolled back automatically when a new version stops running well.");
  await page.goto(`/${appPageHref(noted)}`);
  await expect(row(page, noted.namespace)).toContainText(new RegExp(`ago: ${esc(noted.stack.auto.text)}`));
  await page.goto(`/${appPageHref(manual)}`);
  await expect(row(page, manual.namespace)).not.toContainText("automatically");
});
