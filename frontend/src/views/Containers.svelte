<script>
  import { api } from "../lib/api.js";
  import { address } from "../lib/address.svelte.js";
  import { filterItems } from "../lib/filter.js";
  import { poll } from "../lib/poll.svelte.js";
  import ContainerTable from "../components/ContainerTable.svelte";
  import FilterBar from "../components/FilterBar.svelte";

  let { config } = $props();
  const page = poll(() => api("/api/containers"));
  const all = $derived(page.data?.containers);
  const choices = $derived({ phase: ["Running", "Pending", "Failed"], ...(config.docker ? { platform: ["Kubernetes", "Docker"] } : {}) });
  const text = (c) => `${c.namespace}/${c.name} ${c.images.join(" ")} ${c.status.text} ${c.node}`;
  const shown = $derived(filterItems(all ?? [], address.query, text, ["phase", "platform"]));
</script>

{#if page.error}<p class="err">{page.error}</p>{/if}
{#if !all}
  {#if !page.error}<p class="muted">Loading…</p>{/if}
{:else}
  <h2>Containers ({shown.length})</h2>
  {#each page.data.notices as n}<div class="callout warn small">{n}</div>{/each}
  <FilterBar label="Filter containers" items={all} {choices} />
  {#if shown.length}<ContainerTable containers={shown} reload={page.reload} everywhere />
  {:else}<p class="muted">{all.length ? "No container matches the filter." : "No containers found."}</p>{/if}
{/if}
