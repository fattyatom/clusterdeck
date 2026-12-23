import { fmtAgo } from "./format.js";

// appRows sorts by app and then environment, so an app's environments sit together.
export function appRows(apps) {
  return [...(apps ?? [])].sort((a, b) => a.app.localeCompare(b.app) || (a.env ?? "").localeCompare(b.env ?? ""));
}

export function serviceText(s) {
  let state = s.state;
  if (state === "exited") state = `exited ${s.exitCode}`;
  else if (state === "running" && s.health && s.health !== "none") state = s.health;
  const notes = [state];
  if (s.role !== "service") notes.push(s.role);
  if (s.manual) notes.push("started by hand");
  return notes.join(" · ");
}

export function jobText(j) {
  if (j.result === "unknown") return "not known";
  return j.result === "failed" && j.exitCode ? `failed (exit ${j.exitCode})` : j.result;
}

export function scheduleText(j) {
  if (j.enabled) return j.schedule || "–";
  return j.schedule ? `${j.schedule} (off)` : "off";
}

export function stacksText(run) {
  if (run.failedStacks.length) return `failed: ${run.failedStacks.join(", ")}`;
  if (run.stacks.length > 1) return `${run.stacks.length} stacks`;
  return run.stacks[0] ?? "–";
}

// targetsOf are the versions an app can be asked to go back to: all but the newest.
export const targetsOf = (versions) => (versions ?? []).slice(1);

export const firstTarget = (versions) => targetsOf(versions).find((v) => !v.blocked)?.revision ?? "";

// versionNote says what sets a version apart, or "".
export function versionNote(v) {
  if (v.blocked) return `can't be rolled back to: ${v.blocked}`;
  return v.running ? "running now" : "";
}

// mergeText says what happens in git once a rollback to a version is confirmed.
export function mergeText(v) {
  if (v.review) return `clusterdeck opens a pull request and leaves it for you to merge: ${v.review}.`;
  return "clusterdeck opens a pull request in git and merges it right away, unless files the app uses outside its folder changed too. doco-cd then applies it.";
}

export const imagesText = (images) => (images ?? []).map((i) => i.replace(/@sha256:.*$/, "")).join(", ");

// autoNote says what is known of an app that is rolled back without a person:
// undefined is an app that is not, null one that nothing was done about yet.
export function autoNote(note, now = Date.now()) {
  if (note === undefined) return "";
  if (!note) return "Rolled back automatically when a new version stops running well.";
  return `${fmtAgo(note.at, now)}: ${note.text}`;
}
