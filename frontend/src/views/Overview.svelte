<script>
  import { api } from "../lib/api.js";
  import { poll } from "../lib/poll.svelte.js";
  import { address, filterBy } from "../lib/address.svelte.js";
  import { fmtBytes, fmtCores, fmtAgo } from "../lib/format.js";
  import Badge from "../components/Badge.svelte";
  import ItemLink from "../components/ItemLink.svelte";
  import UsageBar from "../components/UsageBar.svelte";
  import DataTable from "../components/DataTable.svelte";

  const page = poll(() => api("/api/overview"));
  const ov = $derived(page.data);

  const ready = $derived(ov ? ov.nodes.filter((n) => n.ready).length : 0);
  const phases = $derived(ov?.podPhases ?? {});
  const phase = $derived(["Running", "Pending", "Failed"].find((p) => p === address.query.phase) ?? "");
  let nodesEl = $state();
  const pick = (p) => filterBy({ phase: phase === p ? "" : p });
  const pods = $derived(phase ? ov.pods.filter((p) => p.phase === phase) : []);
  const podHead = [
    { title: "Pod", by: (p) => `${p.namespace}/${p.name}` },
    { title: "Node", by: (p) => p.node },
    { title: "Restarts", by: (p) => p.restarts },
  ];
  const warningHead = [
    { title: "When", by: (e) => e.time },
    { title: "Object", by: (e) => `${e.namespace}/${e.object}` },
    { title: "Reason", by: (e) => e.reason },
    "Message",
  ];
</script>

{#if page.error}<p class="err">{page.error}</p>{/if}
{#if !ov}
  {#if !page.error}<p class="muted">Loading…</p>{/if}
{:else}
  <h2>Cluster</h2>
  <div class="kpis">
    <button class="card kpi" onclick={() => nodesEl.scrollIntoView({ behavior: "smooth" })}><div class="v" class:bad={ready < ov.nodes.length}>{ready}/{ov.nodes.length}</div><div class="l">nodes ready</div></button>
    <button class="card kpi" class:on={phase === "Running"} onclick={() => pick("Running")}><div class="v">{phases.Running || 0}</div><div class="l">pods running</div></button>
    <button class="card kpi" class:on={phase === "Pending"} onclick={() => pick("Pending")}><div class="v" class:warn={phases.Pending}>{phases.Pending || 0}</div><div class="l">pods pending</div></button>
    <button class="card kpi" class:on={phase === "Failed"} onclick={() => pick("Failed")}><div class="v" class:bad={phases.Failed}>{phases.Failed || 0}</div><div class="l">pods failed</div></button>
    <div class="card kpi"><div class="v">{ov.namespaces}</div><div class="l">namespaces</div></div>
  </div>

  {#if phase}
    <h2 class="with-controls">{phase} pods ({pods.length}) <button class="small" onclick={() => filterBy({ phase: "" })}>Clear</button></h2>
    {#if pods.length}
      <DataTable name="pods" head={podHead} rows={pods}>
        {#snippet children(rows)}{#each rows as p (p.namespace + "/" + p.name)}
          <tr><td class="mono"><ItemLink owner={p.owner}>{p.namespace}/{p.name}</ItemLink></td><td>{p.node || "–"}</td><td>{p.restarts}</td></tr>
        {/each}{/snippet}
      </DataTable>
    {:else}<p class="muted">No {phase.toLowerCase()} pods.</p>{/if}
  {/if}

  <h2 bind:this={nodesEl}>Nodes</h2>
  {#if !ov.liveUsage}<p class="muted small">metrics-server is not answering, so live usage is not shown.</p>{/if}
  <div class="grid">
    {#each ov.nodes as n (n.name)}
      <div class="card">
        <h3>{n.name} <Badge status={n.status} /></h3>
        <div class="small muted">{n.roles.join(", ") || "worker"} · {n.version} · {n.podCount} pods</div>
        {#if n.pressure.length}<div class="small warn">{n.pressure.join(", ")}</div>{/if}
        <div class="row"><span>CPU</span><span class="muted">{fmtCores(n.cpuUsageMilli)} / {fmtCores(n.cpuAllocatableMilli)}</span></div>
        <UsageBar used={n.cpuUsageMilli} total={n.cpuAllocatableMilli} />
        <div class="row"><span>Memory</span><span class="muted">{fmtBytes(n.memUsageBytes)} / {fmtBytes(n.memAllocatableBytes)}</span></div>
        <UsageBar used={n.memUsageBytes} total={n.memAllocatableBytes} />
      </div>
    {/each}
  </div>

  <h2>Recent warnings</h2>
  {#if ov.warnings.length}
    <DataTable name="warnings" head={warningHead} rows={ov.warnings}>
      {#snippet children(rows)}{#each rows as e}
        <tr><td>{fmtAgo(e.time)}</td><td class="mono"><ItemLink owner={e.owner}>{e.namespace}/{e.object}</ItemLink></td><td>{e.reason}</td><td>{e.message}</td></tr>
      {/each}{/snippet}
    </DataTable>
  {:else}<p class="muted">No warning events.</p>{/if}
{/if}
