<script>
  import { api } from "../lib/api.js";
  import { poll } from "../lib/poll.svelte.js";
  import { fmtAgo, containersHref } from "../lib/format.js";
  import ItemLink from "../components/ItemLink.svelte";
  import DataTable from "../components/DataTable.svelte";

  const page = poll(() => api("/api/overview"));
  const ov = $derived(page.data);

  const ready = $derived(ov ? ov.nodes.filter((n) => n.ready).length : 0);
  const phases = $derived(ov?.podPhases ?? {});
  const podsHref = (phase) => containersHref({ phase, platform: "Kubernetes" });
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
    <a class="card kpi plain" href="#infra"><div class="v" class:bad={ready < ov.nodes.length}>{ready}/{ov.nodes.length}</div><div class="l">nodes ready</div></a>
    <a class="card kpi plain" href={podsHref("Running")}><div class="v">{phases.Running || 0}</div><div class="l">pods running</div></a>
    <a class="card kpi plain" href={podsHref("Pending")}><div class="v" class:warn={phases.Pending}>{phases.Pending || 0}</div><div class="l">pods pending</div></a>
    <a class="card kpi plain" href={podsHref("Failed")}><div class="v" class:bad={phases.Failed}>{phases.Failed || 0}</div><div class="l">pods failed</div></a>
    <div class="card kpi"><div class="v">{ov.namespaces}</div><div class="l">namespaces</div></div>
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
