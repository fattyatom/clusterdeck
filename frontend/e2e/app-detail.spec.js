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

test("a cluster rollback sends the chosen revision after confirming", async ({ page, world }) => {
  const { app, r } = need(
    await world.allRollouts(),
    ({ r }) => r.rollback.mode === "cluster" && r.rollback.allowed && r.history.some((h) => !h.current),
    "a Deployment that may roll back in the cluster to an older revision",
  );
  const target = r.history.find((h) => !h.current);
  await page.goto(`/#rollouts/${app.namespace}/${app.name}`);
  const sec = section(page, r);
  if (r.lastAutoRollback) await expect(sec).toContainText(`revision ${r.lastAutoRollback.from} failed`);
  await historyRow(sec, target).getByRole("button", { name: "Roll back here" }).click();
  const req = page.waitForRequest((q) => q.method() === "POST" && q.url().endsWith(`/api/deployments/${r.namespace}/${r.name}/rollback`));
  await answer(page, { title: "Roll back", text: `Roll back ${r.namespace}/${r.name} from revision ${r.revision} to revision ${target.revision}?`, button: "Roll back" });
  const sent = await req;
  expect(sent.postDataJSON()).toEqual({ revision: target.revision });
  expect((await sent.response()).status()).toBe(200);
  await expect(dialog(page, "Rollback")).toBeVisible();
});

test("a self-healing Argo app opens a rollback pull request instead", async ({ page, world }) => {
  const { app, r } = need(
    await world.allRollouts(),
    ({ r }) => r.rollback.mode === "pull-request" && r.rollback.allowed && r.manager.previousRevision && r.manager.source,
    "a self-healing Argo CD Deployment that rolls back by pull request",
  );
  const m = r.manager;
  await page.goto(`/#rollouts/${app.namespace}/${app.name}`);
  const sec = section(page, r);
  await expect(sec).toContainText("self-heal");
  await expect(sec.getByRole("button", { name: "Roll back here" })).toHaveCount(0);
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

test("a Deployment outside the action namespaces cannot be rolled back", async ({ page, world }) => {
  const { app, r } = need(await world.allRollouts(), ({ r }) => !world.allowed(r.namespace) && r.rollback.mode === "cluster", "a Deployment outside the action namespaces");
  await page.goto(`/#rollouts/${app.namespace}/${app.name}`);
  const sec = section(page, r);
  await expect(sec).toContainText(`Actions are not enabled in namespace ${r.namespace}, so rollback is read-only here.`);
  await expect(sec.getByRole("button", { name: "Roll back to previous" })).toBeDisabled();
  for (const b of await sec.getByRole("button", { name: "Roll back here" }).all()) await expect(b).toBeDisabled();
});

test("Roll back to previous sends no revision, and Cancel sends nothing", async ({ page, world }) => {
  const { app, r } = need(await world.allRollouts(), ({ r }) => r.rollback.mode === "cluster" && r.rollback.allowed, "a Deployment that may roll back in the cluster");
  const path = `/api/deployments/${r.namespace}/${r.name}/rollback`;
  const sent = [];
  await page.route(`**${path}`, (route) => {
    sent.push(route.request().postDataJSON());
    return route.fulfill({ json: { result: "rolled-back-e2e" } });
  });
  await page.goto(`/#rollouts/${app.namespace}/${app.name}`);
  const go = section(page, r).getByRole("button", { name: "Roll back to previous" });
  await go.click();
  await answer(page, { title: "Roll back", text: "to the previous revision?", button: "Cancel" });
  expect(sent).toEqual([]);
  await go.click();
  await answer(page, { title: "Roll back", button: "Roll back" });
  await expect(dialog(page, "Rollback")).toContainText("rolled-back-e2e");
  expect(sent).toEqual([{ revision: 0 }]);
});

test("an older Argo CD sync can be chosen for the rollback pull request", async ({ page, world }) => {
  const { app, r } = need(
    await world.allRollouts(),
    ({ r }) => r.manager.source && r.manager.history.some((s) => s.revision && s.revision !== r.manager.syncRevision),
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
