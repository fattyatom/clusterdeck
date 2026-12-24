import { parseQuery, parseRoute, withQuery } from "./format.js";

// address is the page that is open and the filters in effect, as the browser's
// address says, so that a link, a bookmark and the back button keep them.
export const address = $state({ route: parseRoute(location.hash), query: parseQuery(location.hash) });

export function readAddress() {
  address.route = parseRoute(location.hash);
  address.query = parseQuery(location.hash);
}

// filterBy changes filters of the open page. Each choice is a step for the back
// button; typing is not, so it replaces the address.
export function filterBy(changes, { typing = false } = {}) {
  const next = withQuery(location.hash, changes);
  if (!typing) {
    location.hash = next;
    return;
  }
  history.replaceState(history.state, "", next);
  readAddress();
}
