<script>
  import { bounds, linePath, fmtValue, fmtTime, pointAt } from "../lib/format.js";

  // series: [{label, points}]; limit: how many series to draw (0 = all);
  // highlight: a label to bring forward; onpick(label): a series was clicked;
  // onhover(label|null): the series under the pointer or legend changed;
  // only: the label to draw alone, on a scale of its own; onzoom({from, to}): a
  // part of the time was dragged over; colors: a class for each series.
  let { series, unit, limit = 6, height = 160, highlight = null, only = null, colors = [], onpick, onhover, onzoom } = $props();
  const W = 300;
  const H = 150;
  const alone = $derived(series.filter((s) => s.label === only));
  const shown = $derived(alone.length ? alone : limit ? series.slice(0, limit) : series);
  const b = $derived(bounds(shown));
  const colorOf = (s) => colors[series.indexOf(s)] ?? `c${(series.indexOf(s) % 6) + 1}`;
  const latest = (s) => (s.points.length ? s.points[s.points.length - 1].v : null);

  let hoverT = $state(null); // time under the pointer
  let hoverY = $state(0); // pointer height as a fraction from the top
  let legendHover = $state(null);
  let box = $state();

  const rows = $derived.by(() => {
    if (hoverT == null || !b) return [];
    return shown
      .map((s) => ({ s, p: pointAt(s.points, hoverT) }))
      .filter((r) => r.p)
      .sort((x, y) => y.p.v - x.p.v);
  });
  const at = $derived(rows.length ? rows[0].p.t : null);
  // the series whose value is closest to the pointer is the one a click picks
  const near = $derived.by(() => {
    if (!rows.length) return null;
    const v = b.vMin + (1 - hoverY) * (b.vMax - b.vMin);
    return rows.reduce((best, r) => (Math.abs(r.p.v - v) < Math.abs(best.p.v - v) ? r : best)).s.label;
  });
  const focus = $derived(legendHover ?? (hoverT != null ? near : null) ?? highlight);

  $effect(() => onhover?.(legendHover ?? (hoverT != null ? near : null)));

  const xPct = (t) => ((t - b.tMin) / (b.tMax - b.tMin)) * 100;
  const yPct = (v) => 100 - ((v - b.vMin) / (b.vMax - b.vMin)) * 100;

  function move(e) {
    const r = box.getBoundingClientRect();
    const fx = Math.min(1, Math.max(0, (e.clientX - r.left) / r.width));
    hoverY = Math.min(1, Math.max(0, (e.clientY - r.top) / r.height));
    hoverT = b.tMin + fx * (b.tMax - b.tMin);
    if (dragFrom != null) dragTo = hoverT;
  }

  let dragFrom = $state(null); // where a drag started, and where it is now
  let dragTo = $state(null);
  let zooming = false; // the click that ends a drag picks nothing
  const selection = $derived(dragFrom == null || dragTo == null ? null : { from: Math.min(dragFrom, dragTo), to: Math.max(dragFrom, dragTo) });

  function press(e) {
    zooming = false;
    if (!onzoom || e.button !== 0 || e.pointerType === "touch") return;
    move(e);
    dragFrom = hoverT;
    box.setPointerCapture(e.pointerId);
  }

  function release() {
    const s = selection;
    dragFrom = dragTo = null;
    // Less than two samples is a click, or nothing to draw.
    if (!s || shown[0].points.filter((p) => p.t >= s.from && p.t <= s.to).length < 2) return;
    zooming = true;
    onzoom({ from: Math.round(s.from), to: Math.round(s.to) });
  }

  function key(e) {
    if (!b) return;
    const ts = shown[0]?.points.map((p) => p.t) ?? [];
    if (!ts.length) return;
    const i = at == null ? ts.length - 1 : ts.indexOf(at);
    if (e.key === "ArrowLeft") hoverT = ts[Math.max(0, i - 1)];
    else if (e.key === "ArrowRight") hoverT = ts[Math.min(ts.length - 1, i + 1)];
    else if ((e.key === "Enter" || e.key === " ") && onpick) onpick(near ?? shown[0].label);
    else return;
    e.preventDefault();
  }
</script>

{#if !b}
  <div class="muted small">No data in this range.</div>
{:else}
  <div class="row muted"><span>{fmtValue(b.low, unit)} to {fmtValue(b.high, unit)}</span><span>{at != null ? fmtTime(at, b.tMax - b.tMin) : "latest"}</span></div>
  <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
  <div
    class="plot"
    class:pickable={!!onpick}
    style:height="{height}px"
    bind:this={box}
    role="group"
    tabindex="0"
    aria-label="Time series. Arrow keys step through time{onpick ? ', Enter opens the series' : ''}."
    onpointermove={move}
    onpointerdown={press}
    onpointerup={release}
    onpointercancel={() => (dragFrom = dragTo = null)}
    onpointerleave={() => (hoverT = null)}
    onblur={() => (hoverT = null)}
    onkeydown={key}
    onclick={() => onpick && near && !zooming && onpick(near)}
  >
    <svg viewBox="0 0 {W} {H}" preserveAspectRatio="none" aria-hidden="true">
      {#each shown as s (s.label)}
        <path
          d={linePath(s.points, b, W, H)}
          fill="none"
          stroke="currentColor"
          stroke-width={focus === s.label ? 2.5 : 1.5}
          vector-effect="non-scaling-stroke"
          class={colorOf(s)}
          class:dim={focus && focus !== s.label}
        />
      {/each}
    </svg>
    {#if selection}<div class="selection" style:left="{xPct(selection.from)}%" style:right="{100 - xPct(selection.to)}%"></div>{/if}
    {#if at != null && !selection}
      <div class="cursor" style:left="{xPct(at)}%"></div>
      {#each rows as r (r.s.label)}
        <span class="dot {colorOf(r.s)}" class:dim={focus && focus !== r.s.label} style:left="{xPct(r.p.t)}%" style:top="{yPct(r.p.v)}%"></span>
      {/each}
      <div class="tip" class:flip={xPct(at) > 55} style:left="{xPct(at)}%">
        <div class="muted">{fmtTime(at, b.tMax - b.tMin)}</div>
        {#each rows as r (r.s.label)}
          <div class="tip-row" class:on={focus === r.s.label}><span class="name"><span class="sw {colorOf(r.s)}"></span>{r.s.label}</span><b>{fmtValue(r.p.v, unit)}</b></div>
        {/each}
        {#if onpick && near}<div class="muted hint">click to open {near}</div>{/if}
      </div>
    {/if}
  </div>
  <div class="legend">
    {#each shown as s (s.label)}
      <button
        class="legend-item {colorOf(s)}"
        class:dim={focus && focus !== s.label}
        onmouseenter={() => (legendHover = s.label)}
        onmouseleave={() => (legendHover = null)}
        onfocus={() => (legendHover = s.label)}
        onblur={() => (legendHover = null)}
        onclick={() => onpick?.(s.label)}
        disabled={!onpick}
      ><span class="name">{s.label}</span> {fmtValue(latest(s), unit)}</button>
    {/each}
  </div>
  {#if !alone.length && series.length > shown.length}<div class="small muted">+{series.length - shown.length} more</div>{/if}
{/if}
