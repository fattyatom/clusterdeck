export function fmtDuration(seconds) {
  if (seconds == null || !Number.isFinite(seconds)) return "–";
  const s = Math.max(0, Math.round(seconds));
  if (s === 0) return "done";
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m`;
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  return m ? `${h}h ${m}m` : `${h}h`;
}

const WAIT_TONES = { soak: "info", watch: "info", sync: "info", merge: "good", CI: "warn", health: "warn", human: "warn" };

export function waitTone(row) {
  if (row.health === "failure" || row.ci === "failure") return "bad";
  return WAIT_TONES[row.waiting_on] ?? "muted";
}

export function waitText(row) {
  switch (row.waiting_on) {
    case "soak":
      return `soak · ${fmtDuration(row.soak_remaining_s)} left`;
    case "watch":
      return `watch · ${fmtDuration(row.watch_remaining_s)} left`;
    case "merge":
      return "merge";
    default:
      return row.waiting_on || "–";
  }
}

const DIGEST = /sha256:([0-9a-f]{7})[0-9a-f]{5,}/gi;

export function shortTag(text) {
  return text ? String(text).replace(DIGEST, "$1") : text;
}

function fullChange(row) {
  if (row.from && row.to) return `${row.from} → ${row.to}`;
  return row.to || row.from || "–";
}

export function change(row) {
  return shortTag(fullChange(row));
}

export function changeTitle(row) {
  const full = fullChange(row);
  return full === change(row) ? "" : full;
}

const GATE_MARKS = { success: "✓", failure: "✗", unknown: "?" };

function gate(label, state, detail) {
  const title = [`${label}: ${state}`, detail].filter(Boolean).join(" · ");
  return { text: `${label} ${GATE_MARKS[state] ?? state}`, tone: stateTone(state), title };
}

export function gates(row) {
  const out = [];
  if (row.health && row.health !== "merged" && row.health !== row.argo?.health) out.push(gate("health", row.health, row.health_detail));
  if (row.ci && row.ci !== "merged") out.push(gate("CI", row.ci, row.ci_detail));
  for (const [label, s] of [["soak", row.soak_remaining_s], ["watch", row.watch_remaining_s]]) {
    if (s == null) continue;
    const d = fmtDuration(s);
    out.push({ text: `${label} ${d}`, tone: d === "done" ? "muted" : "info", title: d === "done" ? `${label} window done` : `${label}: ${d} left` });
  }
  return out;
}

const STATE_TONES = { success: "good", pending: "info", failure: "bad", unknown: "muted", merged: "muted" };

export function stateTone(state) {
  return STATE_TONES[state] ?? "muted";
}

export function rowKey(row) {
  return row.pr ? `pr-${row.pr}` : `${row.kind}-${row.app}-${row.env}`;
}
