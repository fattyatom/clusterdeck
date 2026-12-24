// scheduleText says when a task runs, and that it will not when it is off.
export function scheduleText(t) {
  const when = t.schedule ? `${t.schedule}${t.timeZone ? ` (${t.timeZone})` : ""}` : "";
  if (!t.suspended) return when || "–";
  return when ? `${when} (off)` : "off";
}

export const kindText = (t) => t.role.replace("-", " ");

// taskText is what the filter looks in.
export const taskText = (t) => `${t.namespace}/${t.name} ${kindText(t)} ${t.platform} ${t.status.text}`;
