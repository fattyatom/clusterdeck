// settled runs an action and turns whatever happens into what the user is told.
export async function settled(label, fn) {
  try {
    const out = await fn();
    const tone = out?.tone || "good";
    return { ok: tone !== "bad", title: out?.title || label, text: out?.text || out?.result || "(empty)", tone };
  } catch (e) {
    return { ok: false, title: `${label} failed`, text: e.message, tone: "bad" };
  }
}
