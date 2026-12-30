const LOST = "The connection to clusterdeck was lost";
const pause = () => new Promise((done) => setTimeout(done, 1000));

// reach asks the server and reads its answer. A phone that wakes up or changes
// networks drops a request that was fine, so a read is tried three times. An
// action may have been carried out already, so that is sent once.
export async function reach(path, opts, { fetcher = fetch, wait = pause } = {}) {
  const reads = !opts.method;
  for (let left = reads ? 2 : 0; ; left--) {
    try {
      const res = await fetcher(path, opts);
      const type = res.headers.get("Content-Type") || "";
      return { res, body: type.includes("json") ? await res.json() : await res.text() };
    } catch (e) {
      if (!(e instanceof TypeError)) throw e;
      if (!left) throw new Error(reads ? `${LOST}.` : `${LOST}, so this may or may not have been done. Check before trying again.`);
    }
    await wait();
  }
}

export async function api(path, opts = {}) {
  const { res, body } = await reach(path, {
    ...opts,
    headers: { "Content-Type": "application/json", "X-Requested-With": "clusterdeck", ...(opts.headers || {}) },
  });
  const login = loginTarget(res.status, body);
  if (login) {
    location.assign(login);
    return new Promise(() => {});
  }
  if (!res.ok) throw new Error((body && body.error) || `HTTP ${res.status}`);
  return body;
}

export function post(path, body) {
  return api(path, { method: "POST", body: JSON.stringify(body || {}) });
}

export function loginTarget(status, body) {
  if (status !== 401 || !body || typeof body.login !== "string") return null;
  return body.login.startsWith("/auth/login") ? body.login : null;
}
