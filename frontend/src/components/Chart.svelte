<script>
  import { bounds, linePath, fmtValue, fmtTime, pointAt } from "../lib/format.js";

  // series: [{label, points}]; limit: how many series to draw (0 = all);
  // highlight: a label to bring forward; onpick(label): a series was clicked;
  // onhover(label|null): the series under the pointer or legend changed.
  let { series, unit, limit = 6, height = 160, highlight = null, onpick, onhover } = $props();
  const W = 300;
  const H = 150;
  const b = $derived(bounds(series));
  const shown = $derived(limit ? series.slice(0, limit) : series);
  const colorOf = (i) => `c${(i % 6) + 1}`;
  const latest = (s) => (s.points.length ? s.points[s.points.length - 1].v : null);

  let hoverT = $state(null); // time under the pointer
  let hoverY = $state(0); // pointer height as a fraction from the top
  let legendHover = $state(null);
  let box = $state();

  const rows = $derived.by(() => {
    if (hoverT == null || !b) return [];
    return shown
      .map((s, i) => ({ s, i, p: pointAt(s.points, hoverT) }))
      .filter((r) => r.p)
      .sort((x, y) => y.p.v - x.p.v);
  });
  const at = $derived(rows.length ? rows[0].p.t : null);
  // the series whose value is closest to the pointer is the one a click picks
  const near = $derived.by(() => {
    if (!rows.length) return null;
    const v = (1 - hoverY) * b.vMax;
    return rows.reduce((best, r) => (Math.abs(r.p.v - v) < Math.abs(best.p.v - v) ? r : best)).s.label;
  });
  const focus = $derived(legendHover ?? (hoverT != null ? near : null) ?? highlight);

  $effect(() => onhover?.(legendHover ?? (hoverT != null ? near : null)));

  const xPct = (t) => ((t - b.tMin) / (b.tMax - b.tMin)) * 100;
  const yPct = (v) => 100 - (v / b.vMax) * 100;

  function move(e) {
    const r = box.getBoundingClientRect();
    const fx = Math.min(1, Math.max(0, (e.clientX - r.left) / r.width));
    hoverY = Math.min(1, Math.max(0, (e.clientY - r.top) / r.height));
    hoverT = b.tMin + fx * (b.tMax - b.tMin);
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
  <div class="row muted"><span>max {fmtValue(b.vMax / 1.1, unit)}</span><span>{at != null ? fmtTime(at, b.tMax - b.tMin) : "latest"}</span></div>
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
    onpointerleave={() => (hoverT = null)}
    onblur={() => (hoverT = null)}
    onkeydown={key}
    onclick={() => onpick && near && onpick(near)}
  >
    <svg viewBox="0 0 {W} {H}" preserveAspectRatio="none" aria-hidden="true">
      {#each shown as s, i (s.label)}
        <path
          d={linePath(s.points, b, W, H)}
          fill="none"
          stroke="currentColor"
          stroke-width={focus === s.label ? 2.5 : 1.5}
          vector-effect="non-scaling-stroke"
          class={colorOf(i)}
          class:dim={focus && focus !== s.label}
        />
      {/each}
    </svg>
    {#if at != null}
      <div class="cursor" style:left="{xPct(at)}%"></div>
      {#each rows as r (r.s.label)}
        <span class="dot {colorOf(r.i)}" class:dim={focus && focus !== r.s.label} style:left="{xPct(r.p.t)}%" style:top="{yPct(r.p.v)}%"></span>
      {/each}
      <div class="tip" class:flip={xPct(at) > 55} style:left="{xPct(at)}%">
        <div class="muted">{fmtTime(at, b.tMax - b.tMin)}</div>
        {#each rows as r (r.s.label)}
          <div class="tip-row" class:on={focus === r.s.label}><span class="name"><span class="sw {colorOf(r.i)}"></span>{r.s.label}</span><b>{fmtValue(r.p.v, unit)}</b></div>
        {/each}
        {#if onpick && near}<div class="muted hint">click to open {near}</div>{/if}
      </div>
    {/if}
  </div>
  <div class="legend">
    {#each shown as s, i (s.label)}
      <button
        class="legend-item {colorOf(i)}"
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
  {#if series.length > shown.length}<div class="small muted">+{series.length - shown.length} more</div>{/if}
{/if}
