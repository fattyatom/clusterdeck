import { test, expect, need, esc } from "./fixtures.js";
import { fmtDuration } from "../src/lib/inflight.js";

const rowOf = (page, r) => page.getByRole("row", { name: new RegExp(`#${r.pr}\\b`) });

test.beforeEach(async ({ page }) => {
  await page.goto("/#inflight");
  await expect(page.getByRole("heading", { level: 2, name: "In flight" })).toBeVisible();
});

test("every notice from the server is shown above the table", async ({ page, world }) => {
  need(world.inflight.notices, () => true, "an In flight notice");
  for (const n of world.inflight.notices) await expect(page.locator(".callout.warn", { hasText: n })).toBeVisible();
});

test("every pull request links out in a new tab", async ({ page, world }) => {
  const prs = world.inflight.rows.filter((r) => r.pr);
  need(prs, () => true, "an In flight row with a pull request");
  for (const r of prs) {
    const link = page.getByRole("link", { name: `#${r.pr}`, exact: true });
    await expect(link).toHaveAttribute("href", r.url);
    await expect(link).toHaveAttribute("target", "_blank");
    await expect(link).toHaveAttribute("rel", /noopener/);
  }
});

test("rows show the change and flag a failing gate", async ({ page, world }) => {
  const plain = need(world.inflight.rows, (r) => r.pr && r.from && r.to && !/sha256:/.test(r.from + r.to), "a promotion between plain versions");
  await expect(rowOf(page, plain)).toContainText(`${plain.from} → ${plain.to}`);
  const failing = need(world.inflight.rows, (r) => r.pr && (r.health === "failure" || r.ci === "failure"), "a promotion with a failing gate");
  await expect(rowOf(page, failing).locator(".badge.bad").first()).toBeVisible();
});

test("every pull request row names its app and environment", async ({ page, world }) => {
  const prs = world.inflight.rows.filter((r) => r.pr);
  need(prs, () => true, "an In flight row with a pull request");
  for (const r of prs) {
    await expect(rowOf(page, r)).toContainText(r.app);
    await expect(rowOf(page, r)).toContainText(r.env);
  }
});

test("long digests are shortened in the table", async ({ page, world }) => {
  const r = need(world.inflight.rows, (r) => r.pr && /sha256:[0-9a-f]{20,}/.test(r.to), "a promotion to a sha256 digest");
  await expect(rowOf(page, r).locator(".change")).not.toContainText(new RegExp(esc(r.to)));
});

test("the footer states the soak and watch windows", async ({ page, world }) => {
  const { soak_seconds, watch_seconds } = world.inflight;
  await expect(page.getByText(`Soak ${fmtDuration(soak_seconds)}, watch ${fmtDuration(watch_seconds)}.`, { exact: false })).toBeVisible();
});
