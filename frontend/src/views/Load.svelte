<script>
  import { api } from "../lib/api.js";
  import { poll } from "../lib/poll.svelte.js";
  import { address, filterBy } from "../lib/address.svelte.js";
  import { fmtValue, seriesStats, panelTarget } from "../lib/format.js";
  import { appPageHref } from "../lib/catalog.js";
  import Chart from "../components/Chart.svelte";
  import Modal from "../components/Modal.svelte";

  let { config } = $props();
  const RANGES = ["1h", "6h", "24h", "7d"];
  const DEFAULT = "6h";
  const range = $derived(RANGES.includes(address.query.range) ? address.query.range : DEFAULT);
  let results = $state({});

  // Each graph is drawn as its answer comes; only another range clears them first.
  let drawn = "";
  poll(async () => {
    const r = range;
    if (config.metricsProvider === "none") return;
    if (r !== drawn) results = {};
    drawn = r;
    const answers = await Promise.allSettled(config.panels.map(async ({ id }) => {
      try {
        const series = await api(`/api/metrics/${id}?range=${r}`);
        if (r === range) results[id] = { series };
      } catch (e) {
        if (r === range && !results[id]?.series) results[id] = { error: e.message };
        throw e;
      }
    }));
    const failed = answers.find((a) => a.reason);
    if (failed) throw failed.reason;
  }, { every: 60000 });

  // The detail modal: one panel, every series, with links to what each series names.
  let open = $state(false);
  let panel = $state(null);
  let picked = $state(null); // the series chosen in the modal
  let hovered = $state(null); // the series under the pointer in the modal's chart or table
  let apps = $state(null);
  let appsError = $state("");

  const target = $derived(panel ? panelTarget(panel.id) : "");
  const series = $derived(panel ? (results[panel.id]?.series ?? []) : []);
  const rows = $derived(
    series
      .map((s, i) => ({ label: s.label, i, ...seriesStats(s.points) }))
      .sort((a, b) => (b.latest ?? -Infinity) - (a.latest ?? -Infinity)),
  );
  const byNamespace = $derived.by(() => {
    const m = new Map();
    for (const a of apps ?? []) {
      if (!m.has(a.namespace)) m.set(a.namespace, []);
      m.get(a.namespace).push(a);
    }
    return m;
  });

  function show(p, label = null) {
    panel = p;
    picked = label;
    hovered = null;
    open = true;
    if (panelTarget(p.id) === "namespace" && !apps) {
      appsError = "";
      api("/api/apps").then((d) => (apps = d.environments.flatMap((e) => e.groups.flatMap((g) => g.apps)))).catch((e) => (appsError = e.message));
    }
  }

  const pick = (label) => (picked = picked === label ? null : label);
</script>

{#if config.metricsProvider === "none"}
  <div class="notice">No metrics backend is configured. Set METRICS_PROVIDER to signoz or prometheus for history; the Overview tab still shows live usage from metrics-server.</div>
{:else}
  <h2 class="with-controls">
    Load · {config.metricsProvider}
    <span class="segmented" role="group" aria-label="Time range">
      {#each RANGES as r}
        <button class:on={r === range} aria-pressed={r === range} onclick={() => filterBy({ range: r === DEFAULT ? "" : r })}>{r}</button>
      {/each}
    </span>
  </h2>
  <p class="muted small">Hover a chart to read values; click a line or legend entry to see that node or namespace in detail.</p>
  <div class="grid">
    {#each config.panels as p (p.id)}
      <div class="card chart">
        <h3 class="chart-head">{p.title}
          {#if results[p.id]?.series?.length}<button class="small" onclick={() => show(p)}>Details</button>{/if}
        </h3>
        {#if !results[p.id]}<div class="muted small">loading…</div>
        {:else if results[p.id].error}<div class="err small">{results[p.id].error}</div>
        {:else}<Chart series={results[p.id].series} unit={p.unit} onpick={(label) => show(p, label)} />{/if}
      </div>
    {/each}
  </div>
{/if}

<Modal bind:open title={panel?.title ?? ""} subtitle="last {range} · {series.length} {target === 'node' ? 'nodes' : 'namespaces'}" size="lg">
  {#if panel}
    <div class="chart">
      <Chart {series} unit={panel.unit} limit={0} height={260} highlight={hovered ?? picked} onpick={pick} onhover={(l) => (hovered = l)} />
    </div>
    <div class="table-wrap load-table">
      <table>
        <thead><tr><th>{target === "node" ? "Node" : "Namespace"}</th><th>Latest</th><th>Average</th><th>Peak</th><th>{target === "node" ? "" : "Apps"}</th></tr></thead>
        <tbody>
          {#each rows as r (r.label)}
            <tr
              class:on={picked === r.label}
              class:hot={hovered === r.label}
              onmouseenter={() => (hovered = r.label)}
              onmouseleave={() => (hovered = null)}
            >
              <td><button class="link" aria-pressed={picked === r.label} onclick={() => pick(r.label)}><span class="swatch c{(r.i % 6) + 1}"></span>{r.label}</button></td>
              <td>{fmtValue(r.latest, panel.unit)}</td>
              <td>{fmtValue(r.avg, panel.unit)}</td>
              <td>{fmtValue(r.peak, panel.unit)}</td>
              <td class="app-links"><div>
                {#if target === "node"}
                  <a class="button" href="#overview">Node on Overview →</a>
                {:else if appsError}<span class="err small">{appsError}</span>
                {:else if !apps}<span class="muted small">loading…</span>
                {:else if byNamespace.get(r.label)?.length}
                  {#each byNamespace.get(r.label) as a (a.name)}
                    <a class="button" href={appPageHref(a)} title="Open {a.name} in {a.namespace}">{a.name} →</a>
                  {/each}
                {:else}<span class="muted small">no apps</span>{/if}
              </div></td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
  {#snippet footer()}
    {#if picked}<span class="muted small">Showing {picked} · click it again to clear</span>{/if}
    <button class="primary" onclick={() => (open = false)}>Close</button>
  {/snippet}
</Modal>
