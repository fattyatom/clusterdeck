import { fmtAgo, shortRev } from "./format.js";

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

// STAY is chosen instead of a version when only the data goes back.
export const STAY = "stay";

// restores says whether the data can go back together with a choice of version.
export const restores = (versions, to) => !!versions?.[0]?.restores && (to === STAY || !!versions.find((v) => v.revision === to)?.restores);

// BEFORE_UPDATE asks for the copy of the data made as a version was updated.
export const BEFORE_UPDATE = "before-update";

// defaultData is what is chosen for the data until someone picks something else.
export const defaultData = (versions, to) => (targetsOf(versions).find((v) => v.revision === to)?.copiedAt ? BEFORE_UPDATE : "");

// rollbackBody is what is asked for, or null while the choices ask for nothing.
export function rollbackBody(versions, to, backup, confirm) {
  const target = targetsOf(versions).find((v) => v.revision === to);
  const data = restores(versions, to) ? backup : "";
  if (!target && !(to === STAY && data)) return null;
  return { from: versions[0].revision, to: target?.revision ?? "", backup: data, confirm };
}

// dataWarning says what a rollback does to the data of an app.
export function dataWarning(to, backup) {
  if (backup) {
    const kept = to === STAY ? "" : " Its version and settings go back too.";
    return `The app stops while its data is replaced with the older data.${kept} Everything saved after that is lost. The data as it is now is backed up first.`;
  }
  if (to === STAY) return "";
  return "Only the app's version and settings go back. Its data stays as it is now, and an older version may not be able to read data that a newer one changed.";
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
  if (v?.review) return `clusterdeck opens a pull request and leaves it for you to merge: ${v.review}.`;
  return "clusterdeck opens a pull request in git and merges it right away, unless files the app uses outside its folder changed too. doco-cd then applies it.";
}

export const imagesText = (images) => (images ?? []).map((i) => i.replace(/@sha256:.*$/, "")).join(", ");

// deployedWithin is how long doco-cd may take to deploy a commit. Until then the
// version before it can still be running.
const deployedWithin = 10 * 60 * 1000;

// versionAt is the version that ran at a time, or null when that is not certain.
export function versionAt(versions, at) {
  const t = Date.parse(at);
  const v = (versions ?? []).find((v) => Date.parse(v.at) <= t);
  return v && t - Date.parse(v.at) >= deployedWithin ? v : null;
}

// versionName is short: the images that not every version has, or else the commit.
export function versionName(versions, v) {
  const own = (v.images ?? []).filter((i) => !versions.every((o) => o.images?.includes(i)));
  return imagesText(own) || shortRev(v.revision);
}

// newerData names the version a chosen backup is from when that is newer than
// the version to go back to, which may not be able to read it. Else it is "".
export function newerData(versions, to, backups, backup) {
  const taken = (backups ?? []).find((b) => b.id === backup);
  const from = taken && versionAt(versions, taken.at);
  const target = (versions ?? []).findIndex((v) => v.revision === to);
  return from && target > versions.indexOf(from) ? versionName(versions, from) : "";
}

// autoNote says what is known of an app that is rolled back without a person:
// undefined is an app that is not, null one that nothing was done about yet.
export function autoNote(note, now = Date.now()) {
  if (note === undefined) return "";
  if (!note) return "Rolled back automatically when a new version stops running well.";
  return `${fmtAgo(note.at, now)}: ${note.text}`;
}
