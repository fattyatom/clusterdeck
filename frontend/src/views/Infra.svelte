<script>
  import { api } from "../lib/api.js";
  import { poll } from "../lib/poll.svelte.js";
  import { fmtBytes, fmtCores, containersHref } from "../lib/format.js";
  import Badge from "../components/Badge.svelte";
  import Machines from "../components/Machines.svelte";
  import Load from "../components/Load.svelte";
  import UsageBar from "../components/UsageBar.svelte";

  let { config } = $props();
  const page = poll(() => api("/api/overview"));
</script>

{#if page.error}<p class="err">{page.error}</p>{/if}
{#if page.data}
  <h2>Nodes</h2>
  {#if !page.data.liveUsage}<p class="muted small">metrics-server is not answering, so live usage is not shown.</p>{/if}
  <div class="grid">
    {#each page.data.nodes as n (n.name)}
      <div class="card">
        <h3>{n.name} <Badge status={n.status} /></h3>
        <div class="small muted">{n.roles.join(", ") || "worker"} · {n.version} · <a href={containersHref({ q: n.name })}>{n.podCount} pods</a></div>
        {#if n.pressure.length}<div class="small warn">{n.pressure.join(", ")}</div>{/if}
        <div class="row"><span>CPU</span><span class="muted">{fmtCores(n.cpuUsageMilli)} / {fmtCores(n.cpuAllocatableMilli)}</span></div>
        <UsageBar used={n.cpuUsageMilli} total={n.cpuAllocatableMilli} />
        <div class="row"><span>Memory</span><span class="muted">{fmtBytes(n.memUsageBytes)} / {fmtBytes(n.memAllocatableBytes)}</span></div>
        <UsageBar used={n.memUsageBytes} total={n.memAllocatableBytes} />
      </div>
    {/each}
  </div>
{:else if !page.error}<p class="muted">Loading…</p>{/if}
<Machines />
<Load {config} />
