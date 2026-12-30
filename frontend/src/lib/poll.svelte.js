import { untrack } from "svelte";

// polls are those of the open page, for the header to say how old it is.
export const polls = $state([]);

const visible = () => document.visibilityState === "visible";

// poll keeps data up to date while the component that calls it is on screen. It
// asks at once, again when something that read() uses changes, and then after
// every `every` milliseconds, which may depend on the data. A hidden tab asks
// for nothing and catches up when it is shown. A failed try keeps the data, and
// is repeated within ten seconds.
// What asks seldom goes aside: the header then does not call the page old.
export function poll(read, { every = 10000, start = null, aside = false } = {}) {
  const page = $state({ data: start, error: "", at: 0, reload: load });
  const wait = () => {
    const usual = typeof every === "function" ? every(page.data) : every;
    return page.error ? Math.min(usual, 10000) : usual;
  };
  let running = false;
  let turn = 0;
  let asked = 0;
  let timer;

  async function load() {
    const mine = ++turn;
    clearTimeout(timer);
    asked = Date.now();
    let data;
    let error = "";
    try {
      data = await read();
    } catch (e) {
      error = e.message;
    }
    if (!running || mine !== turn) return;
    if (!error) Object.assign(page, { data, at: Date.now() });
    page.error = error;
    timer = setTimeout(() => visible() && load(), wait());
  }

  const catchUp = () => visible() && Date.now() - asked >= wait() && load();

  $effect(() => {
    running = true;
    load();
    return () => {
      running = false;
      clearTimeout(timer);
    };
  });
  $effect(() => {
    if (!aside) untrack(() => polls.push(page));
    document.addEventListener("visibilitychange", catchUp);
    return () => {
      if (!aside) untrack(() => polls.splice(polls.indexOf(page), 1));
      document.removeEventListener("visibilitychange", catchUp);
    };
  });
  return page;
}
