// Every action dialog follows one flow: ask, work, answer, all in the same
// dialog. The requests are held here, because a fast fake cluster would hide
// what the user sees while a slow one works.
import { test, expect, dialog, need, esc } from "./fixtures.js";

const rowOf = (page, x) => page.getByRole("row", { name: new RegExp(`^${esc(x.namespace)}/${esc(x.name)}\\b`) });
const backupJob = ({ jobs, allowed }) => need(jobs, (j) => allowed(j.namespace), "a backup job in the action namespaces");
const restoreTemplate = ({ templates, allowed }) => need(templates, (t) => allowed(t.namespace) && !t.error, "a restore template in the action namespaces");

// hold keeps every POST to path waiting until the returned function answers it.
async function hold(page, path) {
  let count = 0;
  let answer;
  const answered = new Promise((resolve) => (answer = resolve));
  await page.route(`**${path}`, async (route) => {
    if (route.request().method() !== "POST") return route.fallback();
    count++;
    await route.fulfill(await answered);
  });
  return { answer, count: () => count };
}

async function askRunNow(page, world) {
  const j = backupJob(world);
  const held = await hold(page, `/api/cronjobs/${j.namespace}/${j.name}/run`);
  await page.goto("/#tasks");
  const opener = rowOf(page, j).getByRole("button", { name: "Run now" });
  await opener.click();
  return { held, d: dialog(page, "Run now"), go: "Run now", working: "Working…", opener };
}

async function askRestore(page, world) {
  const t = restoreTemplate(world);
  const target = `${t.namespace}/${t.name}`;
  const held = await hold(page, `/api/restores/${target}/run`);
  await page.goto("/#tasks");
  const opener = rowOf(page, t).getByRole("button", { name: "Restore…" });
  await opener.click();
  const d = dialog(page, "Restore");
  await d.getByLabel(`Type ${target} to confirm`).fill(target);
  return { held, d, go: "Run restore", working: "Working…", opener };
}

async function askRollback(page, world) {
  const { offered } = await world.offers();
  const { r } = need(offered, ({ offer }) => offer.kind === "rollback" && world.allowed(offer.namespace), "a rollback");
  const path = `/api/releases/${r.id}/rollback`;
  const plan = await world.get(path);
  const held = await hold(page, path);
  await page.goto(`/#releases/${r.application}`);
  const opener = page.getByRole("listitem", { name: r.id, exact: true }).getByRole("button", { name: /^Roll back to / });
  await opener.click();
  const d = dialog(page, "Roll back");
  await d.getByRole("textbox").fill(plan.confirm);
  return { held, d, go: "Roll back", working: "Working…", opener };
}

for (const [name, ask] of [["a confirmation", askRunNow], ["a form", askRestore], ["a release rollback", askRollback]]) {
  test(`${name} stays open and locked while it works, then shows the answer in place`, async ({ page, world }) => {
    const { held, d, go, working } = await ask(page, world);
    await d.getByRole("button", { name: go, exact: true }).click();
    await expect(d.getByRole("status")).toContainText("Working");
    await expect(d.getByRole("button", { name: working })).toBeDisabled();
    await expect(d.getByRole("button", { name: "Cancel" })).toBeDisabled();
    await expect(d.getByRole("button", { name: "Close" })).toBeDisabled();
    await d.evaluate((el) => el.addEventListener("close", () => (el.dataset.closed = "yes"), { once: true }));
    await page.mouse.click(4, 4);
    await page.keyboard.press("Escape");
    await expect(d).not.toHaveAttribute("data-closed");
    // Chromium closes a dialog on a second Escape even when the first was refused.
    await page.keyboard.press("Escape");
    await page.keyboard.press("Escape");
    await expect(d.getByRole("status")).toBeVisible();

    held.answer({ json: { result: "held-answer-e2e" } });
    await expect(d).toContainText("held-answer-e2e");
    await expect(page.locator("dialog[open]")).toHaveCount(1);
    await expect(d.getByRole("status")).toHaveCount(0);
    const close = d.locator("footer").getByRole("button", { name: "Close" });
    await expect(close).toBeFocused();
    await close.click();
    await expect(page.locator("dialog[open]")).toHaveCount(0);
    expect(held.count()).toBe(1);
  });

  test(`${name} that fails says why, and asks again when opened again`, async ({ page, world, allowApiErrors }) => {
    allowApiErrors();
    const { held, d, go, opener } = await ask(page, world);
    const title = await d.getByRole("heading").innerText();
    await d.getByRole("button", { name: go, exact: true }).click();
    held.answer({ status: 500, json: { error: "held-failure-e2e" } });
    const failed = dialog(page, `${title} failed`);
    await expect(failed.getByRole("alert")).toContainText("held-failure-e2e");
    await page.keyboard.press("Escape");
    await expect(page.locator("dialog[open]")).toHaveCount(0);
    await opener.click();
    await expect(d.getByRole("button", { name: go, exact: true })).toBeVisible();
    await expect(page.getByText("held-failure-e2e")).toHaveCount(0);
  });

  test(`${name} still reports its answer after the user goes back to another page`, async ({ page, world }) => {
    await page.goto("/#overview");
    const { held, d, go } = await ask(page, world);
    await d.getByRole("button", { name: go, exact: true }).click();
    await expect(d.getByRole("status")).toBeVisible();
    await page.goBack();
    await expect(page.getByRole("link", { name: "Overview", includeHidden: true })).toHaveAttribute("aria-current", "page");
    held.answer({ json: { result: "held-answer-e2e" } });
    await expect(page.locator("dialog[open]")).toContainText("held-answer-e2e");
    await expect(page.locator("dialog[open]")).toHaveCount(1);
  });
}

test("an unanswered confirmation closes with Escape or the backdrop and sends nothing", async ({ page, world }) => {
  const { held, d } = await askRunNow(page, world);
  await expect(d).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(d).toBeHidden();
  await rowOf(page, backupJob(world)).getByRole("button", { name: "Run now" }).click();
  await expect(d).toBeVisible();
  await page.mouse.click(4, 4);
  await expect(d).toBeHidden();
  expect(held.count()).toBe(0);
});

// A value with no spaces, like an image digest or a generated name, has nowhere to break by itself.
const LONG = `ghcr.io/example/app@sha256:${"0123456789abcdef".repeat(8)}`;

async function expectFits(d) {
  for (const box of [d, d.locator(".modal-body")]) {
    await expect.poll(() => box.evaluate((el) => el.scrollWidth - el.clientWidth), { message: "nothing runs past the dialog's edge" }).toBe(0);
  }
}

test("a release rollback with long image names fits its dialog", async ({ page, world }) => {
  const { offered } = await world.offers();
  const { r } = need(offered, ({ offer }) => offer.kind === "rollback" && world.allowed(offer.namespace), "a rollback");
  const plan = await world.get(`/api/releases/${r.id}/rollback`);
  await page.route(`**/api/releases/${r.id}/rollback`, (route) => route.fulfill({ json: { ...plan, versions: plan.versions.map((v) => ({ ...v, images: [LONG] })), confirm: LONG } }));
  await page.goto(`/#releases/${r.application}`);
  await page.getByRole("listitem", { name: r.id, exact: true }).getByRole("button", { name: /^Roll back to / }).click();
  const d = dialog(page, "Roll back");
  await expect(d.getByText(LONG, { exact: true }).first()).toBeVisible();
  await expectFits(d);
});

test("a restore with a long description and parameter fits its dialog", async ({ page, world }) => {
  const t = restoreTemplate(world);
  await page.route("**/api/restores", (route) => route.fulfill({ json: [{ ...t, description: LONG, params: [{ name: LONG, default: LONG }] }] }));
  await page.goto("/#tasks");
  await rowOf(page, t).getByRole("button", { name: "Restore…" }).click();
  const d = dialog(page, "Restore");
  await expect(d.getByLabel(LONG)).toBeVisible();
  await expectFits(d);
});

test("a confirmation and its answer with long values fit their dialog", async ({ page, world }) => {
  const j = backupJob(world);
  await page.route("**/api/tasks", (route) => route.fulfill({ json: { tasks: [{ ...j, name: LONG }], notices: [] } }));
  await page.route("**/api/cronjobs/**", (route) => route.fulfill({ json: { result: LONG } }));
  await page.goto("/#tasks");
  await page.getByRole("button", { name: "Run now" }).click();
  const d = dialog(page, "Run now");
  await expect(d).toContainText(LONG);
  await expectFits(d);
  await d.getByRole("button", { name: "Run now", exact: true }).click();
  await expect(d.locator("footer").getByRole("button", { name: "Close" })).toBeVisible();
  await expectFits(d);
});
