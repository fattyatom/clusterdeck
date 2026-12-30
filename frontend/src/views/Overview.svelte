<script>
  import { api } from "../lib/api.js";
  import { poll } from "../lib/poll.svelte.js";
  import { containersHref } from "../lib/format.js";
  import WarningTable from "../components/WarningTable.svelte";

  const page = poll(() => api("/api/overview"));
  const ov = $derived(page.data);

  const ready = $derived(ov ? ov.nodes.filter((n) => n.ready).length : 0);
  const phases = $derived(ov?.podPhases ?? {});
  const podsHref = (phase) => containersHref({ phase, platform: "Kubernetes" });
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
  <WarningTable warnings={ov.warnings} />
{/if}
