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
