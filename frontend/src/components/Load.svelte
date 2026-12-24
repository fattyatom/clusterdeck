<script>
  import { api } from "../lib/api.js";
  import { poll } from "../lib/poll.svelte.js";
  import { address, filterBy } from "../lib/address.svelte.js";
  import { fmtTime, fmtValue, seriesStats, zoomed, containersHref } from "../lib/format.js";
  import Chart from "./Chart.svelte";
  import Modal from "./Modal.svelte";

  let { config } = $props();
  const RANGES = ["1h", "6h", "24h", "7d"];
  const DEFAULT = "6h";
  const range = $derived(RANGES.includes(address.query.range) ? address.query.range : DEFAULT);
  const zoom = $derived(zoomed(address.query));
  const time = $derived(zoom ? `from=${zoom.from}&to=${zoom.to}` : `range=${range}`);
  const timeText = $derived(zoom ? `${fmtTime(zoom.from, 86400000)} to ${fmtTime(zoom.to, 86400000)}` : `last ${range}`);
  const unzoomed = { from: "", to: "" };
  let results = $state({});

  // Each graph is drawn as its answer comes; only another time clears them first.
  let drawn = "";
  poll(async () => {
    const t = time;
    if (config.metricsProvider === "none") return;
    if (t !== drawn) results = {};
    drawn = t;
    const answers = await Promise.allSettled(config.panels.map(async ({ id }) => {
      try {
        const series = await api(`/api/metrics/${id}?${t}`);
        if (t === time) results[id] = { series };
      } catch (e) {
        if (t === time && !results[id]?.series) results[id] = { error: e.message };
        throw e;
      }
    }));
    const failed = answers.find((a) => a.reason);
    if (failed) throw failed.reason;
  }, { every: 60000 });

  // The detail modal: one panel, every series, with a link to the containers behind each.
  let open = $state(false);
  let panel = $state(null);
  let picked = $state(null); // the series chosen in the modal
  let hovered = $state(null); // the series under the pointer in the modal's chart or table

  const series = $derived(panel ? (results[panel.id]?.series ?? []) : []);
  const rows = $derived(
    series
      .map((s, i) => ({ label: s.label, i, ...seriesStats(s.points) }))
      .sort((a, b) => (b.latest ?? -Infinity) - (a.latest ?? -Infinity)),
  );
  function show(p, label = null) {
    panel = p;
    picked = label;
    hovered = null;
    open = true;
  }

  // The heaviest containers of a line first. Text is matched against "namespace/name".
  const behind = (label) => containersHref({ q: panel.by === "namespace" ? `${label}/` : label, platform: "Kubernetes", "sort-containers": `-${panel.column}` });

  const pick = (label) => (picked = picked === label ? null : label);
</script>

{#if config.metricsProvider === "none"}
  <div class="notice">No metrics backend is configured. Set METRICS_PROVIDER to signoz or prometheus to see how the load changed over time.</div>
{:else}
  <h2 class="with-controls">
    Load · {config.metricsProvider}
    <span class="segmented" role="group" aria-label="Time range">
      {#each RANGES as r}
        <button class:on={!zoom && r === range} aria-pressed={!zoom && r === range} onclick={() => filterBy({ range: r === DEFAULT ? "" : r, ...unzoomed })}>{r}</button>
      {/each}
    </span>
    {#if zoom}<span class="muted small">{timeText}</span><button class="small" onclick={() => filterBy(unzoomed)}>Reset zoom</button>{/if}
  </h2>
  <p class="muted small">Hover a chart to read values, drag over it to zoom every chart in, or click a line or legend entry to see that node or namespace in detail.</p>
  <div class="grid">
    {#each config.panels as p (p.id)}
      <div class="card chart">
        <h3 class="chart-head">{p.title}
          {#if results[p.id]?.series?.length}<button class="small" onclick={() => show(p)}>Details</button>{/if}
        </h3>
        {#if !results[p.id]}<div class="muted small">loading…</div>
        {:else if results[p.id].error}<div class="err small">{results[p.id].error}</div>
        {:else}<Chart series={results[p.id].series} unit={p.unit} onpick={(label) => show(p, label)} onzoom={filterBy} />{/if}
      </div>
    {/each}
  </div>
{/if}

<Modal bind:open title={panel?.title ?? ""} subtitle="{timeText} · {series.length} {panel?.by}s" size="lg">
  {#if panel}
    <div class="chart">
      <Chart {series} unit={panel.unit} limit={0} height={260} highlight={hovered} only={picked} onzoom={filterBy} onpick={pick} onhover={(l) => (hovered = l)} />
    </div>
    <div class="table-wrap load-table">
      <table>
        <thead><tr><th>{panel.by === "node" ? "Node" : "Namespace"}</th><th>Latest</th><th>Average</th><th>Peak</th><th></th></tr></thead>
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
              <td><a class="button" href={behind(r.label)}>Containers →</a></td>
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
