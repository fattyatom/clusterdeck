import { fmtAgo } from "./format.js";

// freshness says how old a page is by the oldest of its answers, and whether one
// of them stopped refreshing. Before the first answers it is null.
export function freshness(polls, now = Date.now()) {
  const at = polls.length ? Math.min(...polls.map((p) => p.at)) : 0;
  if (!at) return null;
  const stale = polls.some((p) => p.error);
  return { stale, text: `${stale ? "not refreshing · " : ""}updated ${fmtAgo(at, Math.max(now, at))}` };
}
