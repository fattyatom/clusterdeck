<script>
  import { api } from "../lib/api.js";
  import { address, filterBy } from "../lib/address.svelte.js";
  import { appsHref, withQuery } from "../lib/format.js";
  import { envLabel, envSwitchHref, filterGroups, pickEnv, plural, splitEnvs, twinLinks } from "../lib/catalog.js";
  import Badge from "../components/Badge.svelte";
  import AppPage from "./AppPage.svelte";

  let { config, env = "", group = "" } = $props();

  const ENV_KEY = "clusterdeck.apps.env";
  let catalog = $state(null);
  let error = $state("");
  let backupError = $state("");
  const query = $derived(address.query.q ?? "");
  // Moving between apps and environments keeps the filter.
  const keep = (href) => withQuery(href, { q: query });
  let navOpen = $state(false);

  function remembered() {
    try { return localStorage.getItem(ENV_KEY) || ""; } catch { return ""; }
  }

  const current = $derived(pickEnv(catalog ?? [], env || remembered()));
  const label = $derived(envLabel(current?.id));
  const groups = $derived(current ? filterGroups(current.groups, query) : []);
  const split = $derived(splitEnvs(catalog ?? []));
  const selected = $derived(current && group ? current.groups.find((g) => g.key === group) ?? null : null);
  const twins = $derived(selected ? twinLinks(catalog, current.id, selected.key).map((t) => ({ ...t, href: keep(t.href) })) : []);

  $effect(() => {
    if (current) {
      try { localStorage.setItem(ENV_KEY, current.id); } catch {}
    }
  });

  $effect(() => {
    group;
    navOpen = false;
  });

  async function load() {
    try {
      ({ environments: catalog, backupError } = await api("/api/apps"));
      error = "";
    } catch (e) {
      error = e.message;
    }
  }

  $effect(() => {
    load();
    const timer = setInterval(() => {
      if (document.visibilityState === "visible") load();
    }, 10000);
    return () => clearInterval(timer);
  });

</script>

{#if error && !catalog}<p class="err">{error}</p>
{:else if !catalog}<p class="muted">Loading…</p>
{:else if !catalog.length}<p class="muted">No workloads found.</p>
{:else}
  <div class="apps-layout">
    <aside class="sidebar" class:open={navOpen} aria-label="Applications">
      <nav class="env-switch" aria-label="Environment" style="grid-template-columns: repeat({split.primary.length}, minmax(0, 1fr))">
        {#each split.primary as e (e.id)}
          <a href={keep(envSwitchHref(e, selected?.key))} class:on={e.id === current.id} aria-current={e.id === current.id ? "page" : undefined}>
            {envLabel(e.id)}
            <span class="count">{e.groups.length}</span>
            {#if e.unhealthy}<span class="dot bad" title="{e.unhealthy} unhealthy" aria-label="{e.unhealthy} unhealthy"></span>{/if}
          </a>
        {/each}
      </nav>
      {#if split.secondary.length}
        <div class="env-more small">
          {#each split.secondary as e (e.id)}
            <a href={keep(envSwitchHref(e, selected?.key))} class:on={e.id === current.id} aria-current={e.id === current.id ? "page" : undefined}>
              {envLabel(e.id)} <span class="count">{e.groups.length}</span>
              {#if e.unhealthy}<span class="dot bad" title="{e.unhealthy} unhealthy" aria-label="{e.unhealthy} unhealthy"></span>{/if}
            </a>
          {/each}
        </div>
      {/if}
      <input type="search" placeholder="Filter {label.toLowerCase()} apps…" aria-label="Filter apps" value={query} oninput={(e) => filterBy({ q: e.currentTarget.value }, { typing: true })} />
      <ul class="side-list">
        <li><a href={keep(appsHref(current.id))} class:active={!selected}><span class="side-name">All {label.toLowerCase()} apps</span></a></li>
        {#each groups as g (g.key)}
          <li>
            <a href={keep(appsHref(current.id, g.key))} class:active={selected?.key === g.key} title={g.namespaces.join(", ")}>
              <span class="dot {g.tone}" aria-hidden="true"></span>
              <span class="side-name">{g.key}</span>
              <span class="side-meta">{g.ready}/{g.desired}</span>
              {#if g.backupProblem}<span class="side-flag warn" title="backups {g.backup.text}">⛁</span>{/if}
            </a>
          </li>
        {/each}
        {#if !groups.length}<li class="muted small side-empty">No apps match “{query}”.</li>{/if}
      </ul>
    </aside>

    <section class="apps-main">
      <button class="nav-toggle" onclick={() => (navOpen = !navOpen)} aria-expanded={navOpen}>☰ {label}{selected ? ` / ${selected.key}` : ""}</button>
      {#if error}<p class="err small">Refresh failed: {error}</p>{/if}
      {#if backupError}<p class="warn small">Backups unavailable: {backupError}</p>{/if}

      {#if group && !selected}
        <p class="muted">No app “{group}” in {label.toLowerCase()}. <a href={keep(appsHref(current.id))}>Show all</a></p>
      {:else if selected}
        {#key `${current.id}/${selected.key}`}
          <AppPage {config} env={current.id} group={selected} {twins} reload={load} />
        {/key}
      {:else}
        <h2>{label} <span class="muted small">{plural(current.groups.length, "app")}</span></h2>
        <div class="kpis">
          <div class="card kpi"><div class="v">{current.groups.length}</div><div class="l">apps</div></div>
          <div class="card kpi"><div class="v" class:bad={current.unhealthy}>{current.unhealthy}</div><div class="l">unhealthy</div></div>
          <div class="card kpi"><div class="v">{current.pods}</div><div class="l">pods</div></div>
          <div class="card kpi"><div class="v" class:warn={current.backupProblems}>{current.backupProblems}</div><div class="l">backup problems</div></div>
        </div>
        <div class="grid env-grid">
          {#each groups as g (g.key)}
            <a class="card plain app-tile" href={keep(appsHref(current.id, g.key))}>
              <h3><span class="clamp2">{g.key}</span><Badge status={g.status} /></h3>
              <div class="small muted mono clamp2">{g.namespaces.join(", ")}</div>
              <div class="row"><span>{g.ready}/{g.desired} ready · {plural(g.pods, "pod")}</span>{#if g.restarts}<span class="warn">↻{g.restarts}</span>{/if}</div>
              <div class="tile-badges">
                {#each g.argo as s (s.namespace + s.application)}<Badge status={s.sync} />{/each}
                {#if g.backup}<Badge status={{ ...g.backup, text: `backups ${g.backup.text}` }} />{:else}<span class="small muted">no backups</span>{/if}
              </div>
            </a>
          {/each}
        </div>
      {/if}
    </section>
  </div>
{/if}
