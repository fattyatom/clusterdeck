import { test, expect, need, dialog } from "./fixtures.js";
import { serviceText } from "../src/lib/docker.js";

const row = (page, name) => page.getByRole("row", { name, exact: true });

test("every Docker app shows its health, commit and services", async ({ page, world }) => {
  const { apps } = await world.docker();
  for (const h of ["healthy", "progressing", "degraded"]) need(apps, (a) => a.health === h, `a ${h} Docker app`);
  await page.goto("/#docker");
  for (const a of apps) {
    const r = row(page, a.stack);
    await expect(r).toContainText(a.app);
    await expect(r).toContainText(a.env);
    await expect(r).toContainText(a.revision.slice(0, 7));
    await expect(r.getByText(a.health, { exact: true }).first()).toBeVisible();
    for (const s of a.services) await expect(r).toContainText(`${s.name} ${serviceText(s)}`);
  }
});

test("an app that runs fine but failed to deploy says so", async ({ page, world }) => {
  const { apps } = await world.docker();
  const a = need(apps, (a) => a.failedRun && a.health === "healthy", "a healthy Docker app whose last deployment failed");
  const fine = need(apps, (a) => !a.failedRun, "a Docker app whose last deployment worked");
  await page.goto("/#docker");
  await expect(row(page, a.stack)).toContainText("Last deployment failed");
  await expect(row(page, a.stack)).toContainText(a.failedRun.reason);
  await expect(row(page, fine.stack)).not.toContainText("Last deployment failed");
});

test("scheduled jobs show their result and what stops them", async ({ page, world }) => {
  const { jobs } = await world.docker();
  const failed = need(jobs, (j) => j.result === "failed" && j.exitCode, "a failed Docker job");
  const off = need(jobs, (j) => !j.enabled, "a Docker job that is off");
  const bad = need(jobs, (j) => j.scheduleError, "a Docker job with a rejected schedule");
  await page.goto("/#docker");
  await expect(row(page, `${failed.stack}/${failed.name}`)).toContainText(`failed (exit ${failed.exitCode})`);
  await expect(row(page, `${off.stack}/${off.name}`)).toContainText("(off)");
  await expect(row(page, `${bad.stack}/${bad.name}`)).toContainText(bad.scheduleError);
});

test("runs show the newest pass and why one failed", async ({ page, world }) => {
  const { runs } = await world.docker();
  const failed = need(runs, (r) => r.failedStacks.length, "a failed doco-cd run");
  await page.goto("/#docker");
  await expect(row(page, runs[0].id)).toContainText(runs[0].status);
  await expect(row(page, failed.id)).toContainText(failed.failedStacks[0]);
  await expect(row(page, failed.id)).toContainText(failed.reason);
});

test("a run that stopped because doco-cd was updating itself is not a failure", async ({ page, world }) => {
  const { runs } = await world.docker();
  const update = need(runs, (r) => r.reason === "doco-cd was updating itself", "a doco-cd run stopped by its self-update");
  await page.goto("/#docker");
  await expect(row(page, update.id)).toContainText("doco-cd was updating itself");
  await expect(row(page, update.id)).toContainText("skipped");
  await expect(row(page, update.id)).not.toContainText("failed");
});

test("a section doco-cd refuses is a notice, not an empty list", async ({ page, world }) => {
  const full = await world.docker();
  const notice = "Apps: the doco-cd API key lacks a permission";
  await page.route("**/api/docker", (route) => route.fulfill({ json: { ...full, apps: null, notices: [notice] } }));
  await page.goto("/#docker");
  await expect(page.locator(".callout.warn")).toHaveText(notice);
  await expect(row(page, full.runs[0].id)).toBeVisible();
  await expect(page.getByText("doco-cd manages no apps")).toHaveCount(0);
});

test("a doco-cd without apps says so", async ({ page }) => {
  await page.route("**/api/docker", (route) => route.fulfill({ json: { apps: [], runs: [], jobs: [], notices: [] } }));
  await page.goto("/#docker");
  await expect(page.getByText("doco-cd manages no apps")).toBeVisible();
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
  await expect(page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Backups" })).toBeVisible();
  await expect(page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Docker" })).toHaveCount(0);
  expect(asked).toBe(false);
});

// open shows the rollback dialog of an app, and the versions it must list.
async function open(page, world, name) {
  const { apps, rollbacks } = await world.docker();
  const a = need(apps, (a) => rollbacks.includes(a.stack) && (!name || a.stack === name), "a Docker app that can be rolled back");
  const versions = await world.get(`/api/docker/${a.stack}/versions`);
  await page.goto("/#docker");
  await row(page, a.stack).getByRole("button", { name: "Roll back…" }).click();
  const d = dialog(page, "Roll back");
  await expect(d.getByRole("radio").first()).toBeVisible();
  const backups = versions[0].restores ? await world.get(`/api/docker/${a.stack}/backups`) : [];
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
  await d.getByLabel(/to confirm$/).fill(a.stack);
  const sent = page.waitForRequest((r) => r.method() === "POST");
  await go.click();
  expect((await sent).postDataJSON()).toEqual({ from: versions[0].revision, to: v.revision, backup: "", confirm: a.stack });
  await expect(d).toContainText("Merged pull request #");
  await expect(d).toContainText(/https:\/\/\S+\/pull\/\d+/);
});

// restorable opens the dialog of an app whose data can go back too.
async function restorable(page, world) {
  const { rollbacks } = await world.docker();
  for (const name of rollbacks) {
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
  await d.getByLabel(/to confirm$/).fill(a.stack);
  const sent = page.waitForRequest((r) => r.method() === "POST");
  await go.click();
  expect((await sent).postDataJSON()).toEqual({ from: versions[0].revision, to: v.revision, backup: "before-update", confirm: a.stack });
  await expect(d).toContainText("Merged pull request #");
  await d.getByRole("button", { name: "Close" }).last().click();
  await row(page, a.stack).getByRole("button", { name: "Roll back…" }).click();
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
  await d.getByLabel(/to confirm$/).fill(a.stack);
  const sent = page.waitForRequest((r) => r.method() === "POST");
  await go.click();
  expect((await sent).postDataJSON()).toEqual({ from: versions[0].revision, to: v.revision, backup: backups[1].id, confirm: a.stack });
  await expect(d).toContainText("Merged pull request #");
});

test("only the data of a Docker app goes back, once a backup is chosen", async ({ page, world }) => {
  const { a, versions, backups, d, go, backup } = await restorable(page, world);
  await d.getByRole("radio", { name: /^Stay on the current version/ }).check();
  await d.getByLabel(/to confirm$/).fill(a.stack);
  await expect(go).toBeDisabled();
  await expect(d).toContainText("Pick an earlier version, a backup, or both");
  await backup.first().check();
  const sent = page.waitForRequest((r) => r.method() === "POST");
  await go.click();
  expect((await sent).postDataJSON()).toEqual({ from: versions[0].revision, to: "", backup: backups[0].id, confirm: a.stack });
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
  await d.getByLabel(/to confirm$/).fill(a.stack);
  const sent = page.waitForRequest((r) => r.method() === "POST");
  await go.click();
  expect((await sent).postDataJSON().backup).toBe("");
});

test("an app without a restore step has no choice of data", async ({ page, world }) => {
  const { apps, rollbacks } = await world.docker();
  for (const name of rollbacks) {
    const versions = await world.get(`/api/docker/${name}/versions`);
    if (versions[0].restores) continue;
    need(apps, (a) => a.stack === name, "that app");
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
  const { rollbacks } = await world.docker();
  const all = await Promise.all(rollbacks.map(async (name) => ({ name, versions: await world.get(`/api/docker/${name}/versions`) })));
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
  await d.getByLabel(/to confirm$/).fill(a.stack);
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
  const { apps, rollbacks } = await world.docker();
  const other = need(apps, (a) => !rollbacks.includes(a.stack), "a Docker app that cannot be rolled back");
  await page.goto("/#docker");
  await expect(row(page, other.stack)).toBeVisible();
  await expect(row(page, other.stack).getByRole("button")).toHaveCount(0);
});

test("an app with one version, or versions that can't be read, says so", async ({ page, world, allowApiErrors }) => {
  allowApiErrors();
  const { rollbacks } = await world.docker();
  const [name] = rollbacks;
  await page.route("**/versions", (route) => route.fulfill({ json: [{ revision: "abc1234", title: "first", at: new Date().toISOString() }] }));
  await page.goto("/#docker");
  await row(page, name).getByRole("button", { name: "Roll back…" }).click();
  await expect(dialog(page, "Roll back")).toContainText("There is no earlier version");
  await dialog(page, "Roll back").getByRole("button", { name: "Cancel" }).click();
  await page.route("**/versions", (route) => route.fulfill({ status: 500, json: { error: "github: HTTP 502" } }));
  await row(page, name).getByRole("button", { name: "Roll back…" }).click();
  await expect(dialog(page, "Roll back")).toContainText("github: HTTP 502");
  await expect(dialog(page, "Roll back").getByRole("button", { name: "Roll back", exact: true })).toBeDisabled();
});

test("an app that is rolled back automatically says so, and what was last done", async ({ page, world }) => {
  const { apps, auto } = await world.docker();
  const quiet = need(apps, (a) => auto[a.stack] === null, "an automatic Docker app nothing was done about");
  const noted = need(apps, (a) => auto[a.stack], "an automatic Docker app with a note");
  const manual = need(apps, (a) => !(a.stack in auto), "a Docker app only a person rolls back");
  await page.goto("/#docker");
  await expect(row(page, quiet.stack)).toContainText("Rolled back automatically when a new version stops running well.");
  await expect(row(page, noted.stack)).toContainText(auto[noted.stack].text);
  await expect(row(page, manual.stack)).not.toContainText("automatically");
});
