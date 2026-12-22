export const notice = $state({ open: false, title: "", text: "", tone: "" });

export function show(title, text, tone = "") {
  notice.title = title;
  notice.text = text || "(empty)";
  notice.tone = tone;
  notice.open = true;
}

const NOTHING = { title: "", text: "", label: "Confirm", done: "", run: null };
export const confirmation = $state({ open: false, ...NOTHING, resolve: null });

// confirmAction asks, runs the action and shows its answer, all in one dialog.
// It resolves true or false for how the action went, or null if it never ran.
export function confirmAction(spec) {
  confirmation.resolve?.(null);
  return new Promise((resolve) => {
    Object.assign(confirmation, NOTHING, spec, { open: true, resolve });
  });
}

export function settleConfirmation(ok) {
  const r = confirmation.resolve;
  confirmation.resolve = null;
  r?.(ok);
}
