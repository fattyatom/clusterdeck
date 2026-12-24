<script>
  import { api } from "../lib/api.js";
  import { poll } from "../lib/poll.svelte.js";
  import { appsHref } from "../lib/format.js";
  import { envLabel } from "../lib/catalog.js";
  import { findGroup, releaseColumns, unlistedColumns } from "../lib/releases.js";
  import Releases from "../components/Releases.svelte";
  import Rollout from "../components/Rollout.svelte";

  let { config, target } = $props();
  const page = poll(async () => {
    const catalog = (await api("/api/apps")).environments;
    const group = findGroup(catalog, target)?.group;
    const apps = group ? group.apps : target.app ? [{ namespace: target.namespace, name: target.app }] : [];
    const lists = await Promise.all(apps.map((a) => api(`/api/rollouts/${encodeURIComponent(a.namespace)}/${encodeURIComponent(a.name)}`)));
    return { catalog, rollouts: lists.flat() };
  }, { every: 5000 });
  const catalog = $derived(page.data?.catalog);
  const rollouts = $derived(page.data?.rollouts);
  const error = $derived(page.error);

  const found = $derived(catalog ? findGroup(catalog, target) : null);
  const columns = $derived(found ? releaseColumns(catalog, found.group.key) : unlistedColumns(target.application));
  const title = $derived(found?.group.key ?? target.app ?? target.application);

</script>

<p class="crumbs"><a href="#apps">Apps</a> / {#if found}<a href={appsHref(found.env.id, found.group.key)}>{title}</a>{:else}<strong>{title}</strong>{/if} / Releases</p>

{#if error}<p class="err">{error}</p>{/if}
{#if !rollouts}
  {#if !error}<p class="muted">Loading…</p>{/if}
{:else}
  <h2>{title} {#if found}<span class="tag env-{found.env.id}">{envLabel(found.env.id)}</span>{/if}</h2>
  {#if columns.length && config.releases}
    <Releases {config} {columns} />
  {:else if columns.length}
    <p class="small muted">Releases are not recorded on this clusterdeck: set RELEASES_ENV to turn them on.</p>
  {/if}
  <h3>Deployments{found ? ` in ${envLabel(found.env.id).toLowerCase()}` : ""}</h3>
  {#each rollouts as r (r.namespace + "/" + r.name)}
    <Rollout {config} {r} reload={page.reload} />
  {:else}
    <p class="muted">This app has no Deployments, so there is no rollout history to show.</p>
  {/each}
{/if}
