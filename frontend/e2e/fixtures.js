// Shared e2e fixtures. Every spec imports { test, expect } from here, never
// from @playwright/test directly, so these guards apply to every flow:
//
//   - any uncaught page error or console.error fails the test
//   - any /api response >= 400 fails the test, unless the test calls
//     allowApiErrors() first because the error is the behavior under test
//
// That turns "the page silently broke" into a red build without a reviewer
// having to look at a screenshot.
import { test as base, expect } from "@playwright/test";
import { loadWorld, need, esc } from "./world.js";

export const test = base.extend({
  guard: [
    async ({ page }, use) => {
      const problems = [];
      const state = { allowApi: false };
      page.on("pageerror", (e) => problems.push(`page error: ${e.message}`));
      page.on("console", (m) => {
        // The browser logs a refused API call by itself; that is the same error, not another one.
        const refused = state.allowApi && m.text().startsWith("Failed to load resource") && m.location().url.includes("/api/");
        if (m.type() === "error" && !refused) problems.push(`console.error: ${m.text()}`);
      });
      page.on("response", (r) => {
        const url = new URL(r.url());
        if (url.pathname.startsWith("/api/") && r.status() >= 400 && !state.allowApi) {
          problems.push(`${r.request().method()} ${url.pathname} -> ${r.status()}`);
        }
      });
      await use(state);
      expect(problems, "the page logged errors or an API call failed").toEqual([]);
    },
    { auto: true },
  ],
  allowApiErrors: async ({ guard }, use) => {
    await use(() => (guard.allowApi = true));
  },
  // world: the server's state, read fresh for each test (actions change it).
  world: async ({ request }, use) => {
    await use(await loadWorld(request));
  },
});

export { expect, need, esc };

// dialog returns an open <dialog> by its exact title.
export function dialog(page, title) {
  return page.getByRole("dialog", { name: title, exact: true });
}

// logsOf returns the section with the logs, of an app or a container.
export const logsOf = (page) => page.getByRole("region", { name: "Logs", exact: true });

// answer clicks a button in the in-page confirmation (lib/notify.svelte.js confirmAction())
// after checking it asks the expected question.
export async function answer(page, { title, text, button }) {
  const d = dialog(page, title);
  await expect(d).toBeVisible();
  if (text) await expect(d).toContainText(text);
  const btn = d.getByRole("button", { name: button, exact: true });
  await btn.click();
  // The same dialog shows the answer, often under the same title, so wait for the button, not the title.
  await expect(btn).toBeHidden();
}
