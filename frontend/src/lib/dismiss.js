const DAY = 86400000;

// What was dismissed is kept as { key: when it had last happened }, so that it
// comes back when it happens again.
export const isDismissed = (dismissed, key, time) => Date.parse(time) <= (dismissed[key] ?? -Infinity);

// dismiss forgets what is more than a week old, which no list shows any more.
export function dismiss(dismissed, key, time, now = Date.now()) {
  const kept = Object.entries(dismissed).filter(([, at]) => now - at < 8 * DAY);
  return { ...Object.fromEntries(kept), [key]: Date.parse(time) };
}
