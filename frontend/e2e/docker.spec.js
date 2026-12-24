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

test("runs show the newest pass and why one failed", async ({ page, world }) => {
  const runs = await world.runs();
  const failed = need(runs, (r) => r.failedStacks.length, "a failed doco-cd run");
  await page.goto("/#docker");
  await expect(row(page, runs[0].id)).toContainText(runs[0].state.text);
  await expect(row(page, failed.id)).toContainText(failed.failedStacks[0]);
  await expect(row(page, failed.id)).toContainText(failed.reason);
});

test("a run that stopped because doco-cd was updating itself is not a failure", async ({ page, world }) => {
  const runs = await world.runs();
  const update = need(runs, (r) => r.reason === "doco-cd was updating itself", "a doco-cd run stopped by its self-update");
  await page.goto("/#docker");
  await expect(row(page, update.id)).toContainText("doco-cd was updating itself");
  await expect(row(page, update.id)).toContainText("skipped");
  await expect(row(page, update.id)).not.toContainText("failed");
});

test("apps doco-cd refuses are a notice beside the cluster's apps", async ({ page, world }) => {
  const notice = "Docker: Apps: the doco-cd API key lacks a permission";
  const g = need(world.defaultEnv.groups, (g) => g.apps.every((a) => !a.stack), "an app of the cluster");
  await page.route("**/api/apps", (route) => route.fulfill({ json: { ...world.appsWith((g) => g), notices: [notice] } }));
  await page.goto("/#apps");
  await expect(page.locator(".callout.warn")).toHaveText(notice);
  await expect(page.locator(".app-tile", { hasText: g.key }).first()).toBeVisible();
});

test("runs doco-cd refuses are a notice, and no runs say so", async ({ page }) => {
  const none = "doco-cd remembers no run.";
  await page.route("**/api/docker", (route) => route.fulfill({ json: { runs: null, notices: ["Runs: refused"] } }));
  await page.goto("/#docker");
  await expect(page.locator(".callout.warn")).toHaveText("Runs: refused");
  await expect(page.getByText(none)).toHaveCount(0);
  await page.route("**/api/docker", (route) => route.fulfill({ json: { runs: [], notices: [] } }));
  await page.reload();
  await expect(page.getByText(none)).toBeVisible();
});

test("without doco-cd there is no Docker tab, and its address explains why", async ({ page, world }) => {
  await page.route("**/api/config", (route) => route.fulfill({ json: { ...world.config, docker: false } }));
  let asked = false;
  await page.route("**/api/docker", (route) => {
    asked = true;
    return route.abort();
  });
  await page.goto("/#docker");
  await expect(page.getByText("DOCO_CD_URL and DOCO_CD_API_KEY")).toBeVisible();
  await expect(page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Tasks" })).toBeVisible();
  await expect(page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Docker" })).toHaveCount(0);
  expect(asked).toBe(false);
});

// open shows the rollback dialog of an app, and the versions it must list.
async function open(page, world, name) {
  const a = need(rollable(world), (a) => !name || a.namespace === name, "a Docker app that can be rolled back");
  const versions = await world.get(`/api/docker/${a.namespace}/versions`);
  await page.goto(`/${appPageHref(a)}`);
  await row(page, a.namespace).getByRole("button", { name: "Roll back…" }).click();
  const d = dialog(page, "Roll back");
  await expect(d.getByRole("radio").first()).toBeVisible();
  const backups = versions[0].restores ? await world.get(`/api/docker/${a.namespace}/backups`) : [];
  return { a, versions, backups, d, go: d.getByRole("button", { name: "Roll back", exact: true }), choice: (v) => d.getByRole("radio", { name: new RegExp(v.revision.slice(0, 7)) }) };
}

test("a Docker app goes back to a version once confirmed, and is merged", async ({ page, world }) => {
  const { a, versions, d, go, choice } = await open(page, world);
  const v = need(versions.slice(1), (v) => !v.blocked && !v.review, "a version that can be gone back to");
  await expect(d.getByRole("group", { name: "Go back to" }).getByRole("radio", { name: /^[0-9a-f]{7} / })).toHaveCount(versions.length - 1);
  await expect(d).toContainText(v.title);
  await expect(d).toContainText(v.images[0]);
  await expect(d).toContainText("Its data stays as it is now");
  await choice(v).check();
  await expect(go).toBeDisabled();
  await d.getByLabel(/to confirm$/).fill("something else");
  await expect(go).toBeDisabled();
  await d.getByLabel(/to confirm$/).fill(a.namespace);
  const sent = page.waitForRequest((r) => r.method() === "POST");
  await go.click();
  expect((await sent).postDataJSON()).toEqual({ from: versions[0].revision, to: v.revision, backup: "", confirm: a.namespace });
  await expect(d).toContainText("Merged pull request #");
  await expect(d).toContainText(/https:\/\/\S+\/pull\/\d+/);
});

// restorable opens the dialog of an app whose data can go back too.
async function restorable(page, world) {
  for (const { namespace: name } of rollable(world)) {
    const versions = await world.get(`/api/docker/${name}/versions`);
    if (versions[0].restores) {
      const it = await open(page, world, name);
      const data = it.d.getByRole("group", { name: "Data" });
      await expect(data.getByRole("radio", { name: /^(Keep|Backup from)/ })).toHaveCount(it.backups.length + 1);
      return { ...it, data, before: data.getByRole("radio", { name: /^From just before this version was updated/ }), keep: data.getByRole("radio", { name: /^Keep/ }), backup: data.getByRole("radio", { name: /^Backup from/ }) };
    }
  }
  throw new Error("the demo has no Docker app whose data can go back");
}

test("a rollback brings back the data the version had, unless told otherwise", async ({ page, world }) => {
  const { a, versions, d, go, choice, keep, before } = await restorable(page, world);
  const v = need(versions.slice(1), (v) => v.copiedAt && !v.blocked && !v.review, "a version whose data was copied before it was updated");
  await choice(v).check();
  await expect(before).toBeChecked();
  await expect(d).toContainText("Everything saved after that is lost");
  await d.getByLabel(/to confirm$/).fill(a.namespace);
  const sent = page.waitForRequest((r) => r.method() === "POST");
  await go.click();
  expect((await sent).postDataJSON()).toEqual({ from: versions[0].revision, to: v.revision, backup: "before-update", confirm: a.namespace });
  await expect(d).toContainText("Merged pull request #");
  await d.getByRole("button", { name: "Close" }).last().click();
  await row(page, a.namespace).getByRole("button", { name: "Roll back…" }).click();
  await choice(v).check();
  await keep.check();
  await expect(d).toContainText("Its data stays as it is now");
});

test("every backup shows the version it is from, and one that is too new warns", async ({ page, world }) => {
  const { versions, d, choice, keep, before, backup } = await restorable(page, world);
  const v = need(versions.slice(1), (v) => v.copiedAt, "a version whose data was copied before it was updated");
  const named = (image) => new RegExp(`${image.replaceAll(".", "\\.")}$`);
  await choice(v).check();
  await expect(before).toHaveAccessibleName(named(v.images[0]));
  await expect(backup.first()).toHaveAccessibleName(named(versions[0].images[0]));
  await expect(backup.last()).toHaveAccessibleName(named(v.images[0]));
  const warning = d.getByText("may not be able to read it");
  await backup.first().check();
  await expect(warning).toBeVisible();
  await expect(d).toContainText(`from a newer version, ${versions[0].images[0]}`);
  for (const other of [backup.last(), before, keep]) {
    await other.check();
    await expect(warning).toHaveCount(0);
  }
});

test("a version without a copy of its data keeps the data, and staying offers no copy", async ({ page, world }) => {
  const { versions, d, choice, keep, before } = await restorable(page, world);
  const v = need(versions.slice(1), (v) => !v.copiedAt && !v.blocked, "a version without a copy of its data");
  await choice(v).check();
  await expect(before).toHaveCount(0);
  await expect(keep).toBeChecked();
  await d.getByRole("radio", { name: /^Stay on the current version/ }).check();
  await expect(before).toHaveCount(0);
  await expect(keep).toBeChecked();
});

test("a Docker app goes back together with a backup of its data", async ({ page, world }) => {
  const { a, versions, backups, d, go, choice, keep, backup } = await restorable(page, world);
  const v = need(versions.slice(1), (v) => v.restores && !v.blocked && !v.review, "a version whose data can go back too");
  await choice(v).check();
  await keep.check();
  await expect(d).toContainText("Its data stays as it is now");
  await backup.nth(1).check();
  await expect(d).toContainText("Everything saved after that is lost");
  await expect(d).not.toContainText("Its data stays as it is now");
  await d.getByLabel(/to confirm$/).fill(a.namespace);
  const sent = page.waitForRequest((r) => r.method() === "POST");
  await go.click();
  expect((await sent).postDataJSON()).toEqual({ from: versions[0].revision, to: v.revision, backup: backups[1].id, confirm: a.namespace });
  await expect(d).toContainText("Merged pull request #");
});

test("only the data of a Docker app goes back, once a backup is chosen", async ({ page, world }) => {
  const { a, versions, backups, d, go, backup } = await restorable(page, world);
  await d.getByRole("radio", { name: /^Stay on the current version/ }).check();
  await d.getByLabel(/to confirm$/).fill(a.namespace);
  await expect(go).toBeDisabled();
  await expect(d).toContainText("Pick an earlier version, a backup, or both");
  await backup.first().check();
  const sent = page.waitForRequest((r) => r.method() === "POST");
  await go.click();
  expect((await sent).postDataJSON()).toEqual({ from: versions[0].revision, to: "", backup: backups[0].id, confirm: a.namespace });
  await expect(d).toContainText("Merged pull request #");
});

test("a version from before backups could be restored keeps the data", async ({ page, world }) => {
  const { a, versions, d, go, choice, backup, keep } = await restorable(page, world);
  const v = need(versions.slice(1), (v) => !v.restores && !v.blocked, "a version that cannot restore data");
  await backup.first().check();
  await choice(v).check();
  await expect(backup.first()).toBeDisabled();
  await expect(keep).toBeChecked();
  await expect(d).toContainText("That version can't restore a backup");
  await expect(d).toContainText("Its data stays as it is now");
  await d.getByLabel(/to confirm$/).fill(a.namespace);
  const sent = page.waitForRequest((r) => r.method() === "POST");
  await go.click();
  expect((await sent).postDataJSON().backup).toBe("");
});

test("an app without a restore step has no choice of data", async ({ page, world }) => {
  for (const { namespace: name } of rollable(world)) {
    const versions = await world.get(`/api/docker/${name}/versions`);
    if (versions[0].restores) continue;
    const { d } = await open(page, world, name);
    await expect(d.getByRole("group", { name: "Data" })).toHaveCount(0);
    await expect(d.getByRole("radio", { name: /^Stay/ })).toHaveCount(0);
    return;
  }
  throw new Error("the demo has no Docker app without a restore step");
});

test("backups that are missing or can't be read leave the version choice", async ({ page, world, allowApiErrors }) => {
  allowApiErrors();
  await page.route("**/backups", (route) => route.fulfill({ status: 502, json: { error: "doco-cd gave no usable answer" } }));
  const all = await Promise.all(rollable(world).map(async ({ namespace: name }) => ({ name, versions: await world.get(`/api/docker/${name}/versions`) })));
  const { name } = need(all, (a) => a.versions[0].restores, "a Docker app whose data can go back");
  const { d, go } = await open(page, world, name);
  await expect(d).toContainText("doco-cd gave no usable answer");
  await d.getByLabel(/to confirm$/).fill(name);
  await expect(go).toBeEnabled();
  await d.getByRole("button", { name: "Cancel" }).click();
  await page.route("**/backups", (route) => route.fulfill({ json: [] }));
  await row(page, name).getByRole("button", { name: "Roll back…" }).click();
  await expect(d).toContainText("doco-cd remembers no backup");
});

test("a version whose settings changed is left for a person to merge", async ({ page, world }) => {
  const { a, versions, d, go, choice } = await open(page, world);
  const v = need(versions.slice(1), (v) => v.review, "a version that needs a look");
  await choice(v).check();
  await expect(d).toContainText("leaves it for you to merge");
  await d.getByLabel(/to confirm$/).fill(a.namespace);
  await go.click();
  await expect(d).toContainText("is not merged");
});

test("a version out of reach cannot be chosen, and says why", async ({ page, world }) => {
  const { versions, d, choice } = await open(page, world);
  const v = need(versions.slice(1), (v) => v.blocked, "a version that cannot be gone back to");
  await expect(choice(v)).toBeDisabled();
  await expect(d).toContainText(v.blocked);
});

test("only apps the server names have a rollback", async ({ page, world }) => {
  const other = need(world.stacks, (a) => !a.stack.canRollBack, "a Docker app that cannot be rolled back");
  await page.goto(`/${appPageHref(other)}`);
  await expect(row(page, other.namespace)).toBeVisible();
  await expect(row(page, other.namespace).getByRole("button")).toHaveCount(0);
});

test("an app with one version, or versions that can't be read, says so", async ({ page, world, allowApiErrors }) => {
  allowApiErrors();
  const a = need(rollable(world), () => true, "a Docker app that can be rolled back");
  const name = a.namespace;
  await page.route("**/versions", (route) => route.fulfill({ json: [{ revision: "abc1234", title: "first", at: new Date().toISOString() }] }));
  await page.goto(`/${appPageHref(a)}`);
  await row(page, name).getByRole("button", { name: "Roll back…" }).click();
  await expect(dialog(page, "Roll back")).toContainText("There is no earlier version");
  await dialog(page, "Roll back").getByRole("button", { name: "Cancel" }).click();
  await page.route("**/versions", (route) => route.fulfill({ status: 500, json: { error: "github: HTTP 502" } }));
  await row(page, name).getByRole("button", { name: "Roll back…" }).click();
  await expect(dialog(page, "Roll back")).toContainText("github: HTTP 502");
  await expect(dialog(page, "Roll back").getByRole("button", { name: "Roll back", exact: true })).toBeDisabled();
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
