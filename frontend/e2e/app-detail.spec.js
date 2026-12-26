import { test, expect, answer, dialog, need, esc } from "./fixtures.js";
import { shortRev } from "../src/lib/format.js";

const section = (page, r) => page.locator("section.rollout", { has: page.getByText(`deployment/${r.name}`, { exact: true }) });
const historyRow = (sec, h) => sec.getByRole("row", { name: new RegExp(`^${h.revision}\\b.*${esc(h.images[0])}`) });

test("an Argo CD app shows its pipeline, revisions and syncs", async ({ page, world }) => {
  const { app, r } = need(await world.allRollouts(), ({ r }) => r.manager.kind === "argocd" && r.manager.history.length && r.history.some((h) => h.current), "a Deployment managed by Argo CD with sync history and a current revision");
  await page.goto(`/#rollouts/${app.namespace}/${app.name}`);
  const sec = section(page, r);
  await expect(sec.getByRole("list", { name: "Rollout stages" }).getByRole("listitem")).toHaveText(r.stages.map((s) => new RegExp(esc(s.name))));
  await expect(sec).toContainText(`Argo CD ${r.manager.application} · ${r.manager.autoSync ? "auto-sync" : "manual sync"}`);
  const current = r.history.find((h) => h.current);
  await expect(historyRow(sec, current)).toContainText("current");
  await expect(sec.getByRole("heading", { name: "Argo CD syncs" })).toBeVisible();
});

test("a rollback opens a pull request to the commit before", async ({ page, world }) => {
  const { app, r } = need(
    await world.allRollouts(),
    ({ r }) => r.rollback.allowed,
    "a Deployment that may be rolled back",
  );
  const m = r.manager;
  await page.goto(`/#rollouts/${app.namespace}/${app.name}`);
  const sec = section(page, r);
  await sec.getByRole("button", { name: `Open rollback PR to ${shortRev(m.previousRevision)}` }).click();
  const req = page.waitForRequest((q) => q.method() === "POST" && q.url().endsWith(`/api/argo/${m.namespace}/${m.application}/rollback-pr`));
  await answer(page, { title: "Open rollback PR", text: m.source.path, button: "Open PR" });
  const sent = await req;
  expect(sent.postDataJSON()).toEqual({ revision: m.previousRevision });
  const url = (await (await sent.response()).json()).result.match(/https:\/\/\S+/)[0];
  await expect(dialog(page, "Rollback pull request").getByRole("link", { name: url })).toHaveAttribute("target", "_blank");
});

test("an app without Deployments says there is no history", async ({ page }) => {
  await page.goto("/#rollouts/zz-no-namespace/zz-ghost");
  await expect(page.getByText("This app has no Deployments")).toBeVisible();
});

for (const [name, find, reason] of [
  ["outside the action namespaces", (world, r) => !world.allowed(r.namespace) && r.manager.source, "so rollback is read-only here"],
  ["that Argo CD does not manage", (world, r) => world.allowed(r.namespace) && r.manager.kind === "none", "Argo CD does not manage this Deployment"],
]) {
  test(`a Deployment ${name} offers no rollback and says why`, async ({ page, world }) => {
    const { app, r } = need(await world.allRollouts(), ({ r }) => find(world, r), `a Deployment ${name}`);
    await page.goto(`/#rollouts/${app.namespace}/${app.name}`);
    const sec = section(page, r);
    await expect(sec).toContainText(reason);
    await expect(sec.getByRole("heading", { name: "Revisions" })).toBeVisible();
    await expect(sec.getByRole("button")).toHaveCount(0);
  });
}

test("an older Argo CD sync can be chosen for the rollback pull request", async ({ page, world }) => {
  const { app, r } = need(
    await world.allRollouts(),
    ({ r }) => r.rollback.allowed && r.manager.history.some((s) => s.revision && s.revision !== r.manager.syncRevision),
    "an Argo CD Deployment with an older sync",
  );
  const m = r.manager;
  const old = m.history.find((s) => s.revision && s.revision !== m.syncRevision);
  let body;
  await page.route(`**/api/argo/${m.namespace}/${m.application}/rollback-pr`, (route) => {
    body = route.request().postDataJSON();
    return route.fulfill({ json: { result: "opened-e2e" } });
  });
  await page.goto(`/#rollouts/${app.namespace}/${app.name}`);
  const sec = section(page, r);
  await expect(sec.getByRole("button", { name: "Rollback PR to this" })).toHaveCount(m.history.filter((s) => s.revision && s.revision !== m.syncRevision).length);
  await sec.getByRole("row", { name: new RegExp(`^${old.id} ${shortRev(old.revision)}`) }).getByRole("button").click();
  await answer(page, { title: "Open rollback PR", text: `to ${shortRev(old.revision)}?`, button: "Open PR" });
  await expect(dialog(page, "Rollback pull request")).toContainText("opened-e2e");
  expect(body).toEqual({ revision: old.revision });
});
