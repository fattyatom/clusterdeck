import { fmtAgo } from "./format.js";

// activityDelay is how long to wait before asking for the activity again.
export const activityDelay = (data) => (data?.refreshing ? 2000 : 10000);

const PULLS_OLD_MS = 2 * 60000;

// pullsText says when the pull requests shown are missing or old. A refresh of
// recent ones is routine and stays quiet.
export function pullsText(data, now = Date.now()) {
  if (!data.refreshing) return "";
  if (!data.pullsAt) return "Reading pull requests from GitHub…";
  return now - Date.parse(data.pullsAt) >= PULLS_OLD_MS ? `Pull requests are from ${fmtAgo(data.pullsAt, now)}. Refreshing…` : "";
}
