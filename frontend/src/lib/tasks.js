// scheduleText says when a task runs, and that it will not when it is off.
export function scheduleText(t) {
  const when = t.schedule ? `${t.schedule}${t.timeZone ? ` (${t.timeZone})` : ""}` : "";
  if (!t.suspended) return when || "–";
  return when ? `${when} (off)` : "off";
}

export const kindText = (t) => t.role.replace("-", " ");

export const inTrouble = (t) => t.status.tone === "bad" || t.status.tone === "warn";

// filterTasks keeps the tasks whose text has every word that was typed.
export function filterTasks(tasks, { q = "", state = "" }) {
  const words = q.toLowerCase().split(/\s+/).filter(Boolean);
  return tasks.filter((t) => {
    const text = `${t.namespace}/${t.name} ${kindText(t)} ${t.platform} ${t.status.text}`.toLowerCase();
    return (state !== "trouble" || inTrouble(t)) && words.every((w) => text.includes(w));
  });
}
