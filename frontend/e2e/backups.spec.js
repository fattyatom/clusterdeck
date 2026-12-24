// The Backups tab must match what the server reports: every job and restore
// template is listed, and actions are offered exactly in the namespaces
// /api/config lists as actionNamespaces. The expectations come from the API,
// not from names in hack/demo, so a change to the demo's data or scope cannot
// leave this spec checking the wrong rows.
import { test, expect, answer, dialog, need, esc } from "./fixtures.js";

const rowOf = (page, ns, name) => page.getByRole("row", { name: new RegExp(`^${esc(ns)}/${esc(name)}\\b`) });

test.beforeEach(async ({ page }) => {
  await page.goto("/#backups");
  await expect(page.getByRole("heading", { level: 2, name: "Backups & restore checks" })).toBeVisible();
});

test("every labelled CronJob is listed with its kind, description and health", async ({ page, world }) => {
  const { jobs } = world;
  need(jobs, () => true, "a backup job");
  for (const j of jobs) {
    const row = rowOf(page, j.namespace, j.name);
    await expect(row).toContainText(j.role === "backup" ? "backup" : "restore check");
    if (j.description) await expect(row).toContainText(j.description);
    await expect(row).toContainText(j.status.text);
  }
});

test("Run now and Restore are offered exactly in namespaces where actions are allowed", async ({ page, world }) => {
  const { jobs, templates, allowed } = world;
  const rows = [
    ...jobs.map((j) => ({ ns: j.namespace, name: j.name, button: "Run now" })),
    ...templates.filter((t) => !t.error).map((t) => ({ ns: t.namespace, name: t.name, button: "Restore…" })),
  ];
  // Without rows on both sides of the scope this test would prove nothing.
  expect(rows.some((r) => allowed(r.ns)), "need a row inside the action namespaces").toBe(true);
  expect(rows.some((r) => !allowed(r.ns)), "need a row outside the action namespaces").toBe(true);
  for (const r of rows) {
    await expect(rowOf(page, r.ns, r.name).getByRole("button", { name: r.button }), `${r.ns}/${r.name}`).toHaveCount(allowed(r.ns) ? 1 : 0);
  }
});

test("Run now asks first, then starts a job and reports its name", async ({ page, world }) => {
  const { jobs, allowed } = world;
  const j = need(jobs, (j) => allowed(j.namespace), "a backup job in the action namespaces");
  await rowOf(page, j.namespace, j.name).getByRole("button", { name: "Run now" }).click();
  const req = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith(`/api/cronjobs/${j.namespace}/${j.name}/run`));
  await answer(page, { title: "Run now", text: `Run ${j.namespace}/${j.name} now?`, button: "Run now" });
  const res = await (await req).response();
  expect(res.status()).toBe(200);
  await expect(dialog(page, "Run now")).toContainText((await res.json()).result);
});

test("a restore stays disabled until the target is typed exactly", async ({ page, world }) => {
  const { templates, allowed } = world;
  const t = need(templates, (t) => allowed(t.namespace) && !t.error, "a restore template in the action namespaces");
  const target = `${t.namespace}/${t.name}`;
  await rowOf(page, t.namespace, t.name).getByRole("button", { name: "Restore…" }).click();
  const d = dialog(page, "Restore");
  await expect(d).toContainText("overwrites live data");
  const run = d.getByRole("button", { name: "Run restore" });
  const confirm = d.getByLabel(`Type ${target} to confirm`);
  await expect(run).toBeDisabled();
  await confirm.fill(target.slice(0, -1));
  await expect(run).toBeDisabled();
  const params = Object.fromEntries(t.params.map((p) => [p.name, `${p.name.toLowerCase()}-e2e`]));
  for (const [name, value] of Object.entries(params)) await d.getByLabel(name, { exact: true }).fill(value);
  await confirm.fill(target);
  const req = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith(`/api/restores/${target}/run`));
  await run.click();
  const sent = await req;
  expect(sent.postDataJSON()).toEqual({ confirm: target, params });
  const res = await sent.response();
  expect(res.status()).toBe(200);
  await expect(page.locator("dialog[open]").filter({ hasText: (await res.json()).result })).toBeVisible();
});

test("cancelling a restore sends nothing", async ({ page, world }) => {
  const { templates, allowed } = world;
  const t = need(templates, (t) => allowed(t.namespace) && !t.error, "a restore template in the action namespaces");
  let posted = false;
  page.on("request", (r) => r.method() === "POST" && (posted = true));
  await rowOf(page, t.namespace, t.name).getByRole("button", { name: "Restore…" }).click();
  await dialog(page, "Restore").getByRole("button", { name: "Cancel" }).click();
  await expect(dialog(page, "Restore")).toBeHidden();
  expect(posted).toBe(false);
});
