<script>
  import { api } from "../lib/api.js";
  import { appsHref } from "../lib/format.js";
  import { PLATFORM, buildCatalog, filterGroups, groupTone, pickEnv } from "../lib/catalog.js";
  import Badge from "../components/Badge.svelte";
  import AppPage from "./AppPage.svelte";

  let { config, env = "", group = "" } = $props();

  const ENV_KEY = "clusterdeck.apps.env";
  let apps = $state(null);
  let jobs = $state([]);
  let templates = $state([]);
  let error = $state("");
  let backupError = $state("");
  let query = $state("");
  let navOpen = $state(false);

  function remembered() {
    try { return localStorage.getItem(ENV_KEY) || ""; } catch { return ""; }
  }

  const catalog = $derived(apps ? buildCatalog(apps, jobs, templates) : []);
  const current = $derived(pickEnv(catalog, env || remembered()));
  const groups = $derived(current ? filterGroups(current.groups, query) : []);
  const primary = $derived(catalog.some((e) => e.id !== PLATFORM) ? catalog.filter((e) => e.id !== PLATFORM) : catalog);
  const secondary = $derived(catalog.filter((e) => !primary.includes(e)));
  const plural = (n, word) => `${n} ${word}${n === 1 ? "" : "s"}`;
  const selected = $derived(current && group ? current.groups.find((g) => g.key === group) ?? null : null);
  const twins = $derived(
    selected
      ? catalog.filter((e) => e.id !== current.id && e.groups.some((g) => g.key === selected.key)).map((e) => ({ label: e.label, href: appsHref(e.id, selected.key) }))
      : [],
  );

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
      apps = await api("/api/apps");
      error = "";
    } catch (e) {
      error = e.message;
    }
    try {
      [jobs, templates] = await Promise.all([api("/api/backups"), api("/api/restores")]);
      backupError = "";
    } catch (e) {
      backupError = e.message;
    }
  }

  $effect(() => {
    load();
    const timer = setInterval(() => {
      if (document.visibilityState === "visible") load();
    }, 10000);
    return () => clearInterval(timer);
  });

  const switchHref = (e) => appsHref(e.id, selected && e.groups.some((g) => g.key === selected.key) ? selected.key : "");
</script>

{#if error && !apps}<p class="err">{error}</p>
{:else if !apps}<p class="muted">Loading…</p>
{:else if !catalog.length}<p class="muted">No workloads found.</p>
{:else}
  <div class="apps-layout">
    <aside class="sidebar" class:open={navOpen} aria-label="Applications">
      <nav class="env-switch" aria-label="Environment" style="grid-template-columns: repeat({primary.length}, minmax(0, 1fr))">
        {#each primary as e (e.id)}
          <a href={switchHref(e)} class:on={e.id === current.id} aria-current={e.id === current.id ? "page" : undefined}>
            {e.label}
            <span class="count">{e.groups.length}</span>
            {#if e.unhealthy}<span class="dot bad" title="{e.unhealthy} unhealthy" aria-label="{e.unhealthy} unhealthy"></span>{/if}
          </a>
        {/each}
      </nav>
      {#if secondary.length}
        <div class="env-more small">
          {#each secondary as e (e.id)}
            <a href={switchHref(e)} class:on={e.id === current.id} aria-current={e.id === current.id ? "page" : undefined}>
              {e.label} <span class="count">{e.groups.length}</span>
              {#if e.unhealthy}<span class="dot bad" title="{e.unhealthy} unhealthy" aria-label="{e.unhealthy} unhealthy"></span>{/if}
            </a>
          {/each}
        </div>
      {/if}
      <input type="search" placeholder="Filter {current.label.toLowerCase()} apps…" aria-label="Filter apps" bind:value={query} />
      <ul class="side-list">
        <li><a href={appsHref(current.id)} class:active={!selected}><span class="side-name">All {current.label.toLowerCase()} apps</span></a></li>
        {#each groups as g (g.key)}
          <li>
            <a href={appsHref(current.id, g.key)} class:active={selected?.key === g.key} title={g.namespaces.join(", ")}>
              <span class="dot {groupTone(g)}" aria-hidden="true"></span>
              <span class="side-name">{g.key}</span>
              <span class="side-meta">{g.ready}/{g.desired}</span>
              {#if g.backup && g.backup !== "ok" && g.backup !== "running"}<span class="side-flag warn" title="backups {g.backup}">⛁</span>{/if}
            </a>
          </li>
        {/each}
        {#if !groups.length}<li class="muted small side-empty">No apps match “{query}”.</li>{/if}
      </ul>
    </aside>

    <section class="apps-main">
      <button class="nav-toggle" onclick={() => (navOpen = !navOpen)} aria-expanded={navOpen}>☰ {current.label}{selected ? ` / ${selected.key}` : ""}</button>
      {#if error}<p class="err small">Refresh failed: {error}</p>{/if}
      {#if backupError}<p class="warn small">Backups unavailable: {backupError}</p>{/if}

      {#if group && !selected}
        <p class="muted">No app “{group}” in {current.label.toLowerCase()}. <a href={appsHref(current.id)}>Show all</a></p>
      {:else if selected}
        {#key `${current.id}/${selected.key}`}
          <AppPage {config} env={current.id} group={selected} {twins} reload={load} />
        {/key}
      {:else}
        <h2>{current.label} <span class="muted small">{plural(current.groups.length, "app")}</span></h2>
        <div class="kpis">
          <div class="card kpi"><div class="v">{current.groups.length}</div><div class="l">apps</div></div>
          <div class="card kpi"><div class="v" class:bad={current.unhealthy}>{current.unhealthy}</div><div class="l">unhealthy</div></div>
          <div class="card kpi"><div class="v">{current.groups.reduce((n, g) => n + g.pods, 0)}</div><div class="l">pods</div></div>
          <div class="card kpi"><div class="v" class:warn={current.backupProblems}>{current.backupProblems}</div><div class="l">backup problems</div></div>
        </div>
        <div class="grid env-grid">
          {#each groups as g (g.key)}
            <a class="card plain app-tile" href={appsHref(current.id, g.key)}>
              <h3><span class="clamp2">{g.key}</span><Badge status={g.unhealthy ? "failed" : "ok"} label={g.unhealthy ? "unhealthy" : "healthy"} /></h3>
              <div class="small muted mono clamp2">{g.namespaces.join(", ")}</div>
              <div class="row"><span>{g.ready}/{g.desired} ready · {plural(g.pods, "pod")}</span>{#if g.restarts}<span class="warn">↻{g.restarts}</span>{/if}</div>
              <div class="tile-badges">
                {#each g.argo as s (s.namespace + s.application)}<Badge status={s.sync || "unknown"} />{/each}
                {#if g.backup}<Badge status={g.backup} label="backups {g.backup}" />{:else}<span class="small muted">no backups</span>{/if}
              </div>
            </a>
          {/each}
        </div>
      {/if}
    </section>
  </div>
{/if}
