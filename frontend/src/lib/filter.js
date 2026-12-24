// matches says whether a text has every word that was typed.
export function matches(text, typed) {
  const lower = text.toLowerCase();
  return (typed ?? "").toLowerCase().split(/\s+/).every((word) => lower.includes(word));
}

export const inTrouble = (item) => item.status.tone === "bad" || item.status.tone === "warn";

// filterItems keeps what the address of a page asks for: q has words to look for
// in an item's text, state=trouble keeps what is in trouble, and each of the
// fields has to be equal where the address names it.
export function filterItems(items, query, text, fields = []) {
  return items.filter((item) =>
    (query.state !== "trouble" || inTrouble(item)) && fields.every((f) => !query[f] || item[f] === query[f]) && matches(text(item), query.q),
  );
}
