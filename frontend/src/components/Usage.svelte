<script>
  import { api } from "../lib/api.js";
  import { address, filterBy } from "../lib/address.svelte.js";
  import { timeOf } from "../lib/format.js";
  import { poll } from "../lib/poll.svelte.js";
  import Chart from "./Chart.svelte";
  import TimeRange from "./TimeRange.svelte";

  // The CPU and memory of containers over time: path is where their API starts,
  // onpick(name) opens one of them. The logs below are of the same time.
  let { path, onpick } = $props();
  const time = $derived(timeOf(address.query));
  const page = poll(() => api(`${path}/usage?${time.params}`), { every: 60000 });
  const GRAPHS = [["CPU", "cpu", "cores"], ["Memory", "memory", "bytes"]];
</script>

<section class="panel" aria-label="CPU and memory">
  <h3 class="with-controls">CPU and memory <TimeRange /></h3>
  {#if page.error}<p class="err">{page.error}</p>{/if}
  {#if page.data}
    <div class="grid halves">
      {#each GRAPHS as [title, key, unit]}
        <div class="chart"><h4>{title}</h4><Chart series={page.data[key]} {unit} limit={0} {onpick} onzoom={filterBy} /></div>
      {/each}
    </div>
  {:else if !page.error}<p class="muted">Loading…</p>{/if}
</section>
