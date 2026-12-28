<script>
  import { api } from "../lib/api.js";
  import { address, filterBy } from "../lib/address.svelte.js";
  import { appsHref, logsHref, timeOf } from "../lib/format.js";
  import { envLabel, plural } from "../lib/catalog.js";
  import { fmtLogTime, highlight } from "../lib/logs.js";
  import { poll } from "../lib/poll.svelte.js";
  import Chart from "../components/Chart.svelte";
  import TimeRange from "../components/TimeRange.svelte";

  let { env, group } = $props();
  const LEVELS = [["", "All lines"], ["warn", "Warnings"], ["error", "Errors"]];
  const time = $derived(timeOf(address.query));
  const level = $derived(address.query.level ?? "");
  const q = $derived(address.query.q ?? "");
  const page = poll(() => api(`/api/apps/${encodeURIComponent(env)}/${encodeURIComponent(group)}/logs?${time.params}&${new URLSearchParams({ level, q })}`), { every: 30000 });
  const found = $derived(page.data);
  let open = $state(null); // the line whose fields are shown

  const keyOf = (l) => `${l.time} ${l.source} ${l.text}`;
  // Everything the app wrote in the minute before and after a line.
  const around = (l) => logsHref(env, group, { from: String(Date.parse(l.time) - 60000), to: String(Date.parse(l.time) + 60000), line: l.time });
</script>

<h2 class="with-controls">Logs · {group} <span class="tag env-{env}">{envLabel(env)}</span> <TimeRange /></h2>
<p class="small"><a href={appsHref(env, group)}>← {group}</a> <span class="muted">· every container of the app, those that are gone included</span></p>
<div class="filter">
  <input type="search" placeholder="Text to find, then Enter" aria-label="Search the logs" value={q} onchange={(e) => filterBy({ q: e.currentTarget.value.trim() })} />
  <span class="segmented" role="group" aria-label="level">
    {#each LEVELS as [id, label]}
      <button class:on={level === id} aria-pressed={level === id} onclick={() => filterBy({ level: id })}>{label}</button>
    {/each}
  </span>
</div>

{#if page.error}<p class="err">{page.error}</p>{/if}
{#if !found}
  {#if !page.error}<p class="muted">Loading…</p>{/if}
{:else}
  {#each found.notices as n}<div class="callout warn small">{n}</div>{/each}
  <div class="card chart">
    <h3>Errors and warnings</h3>
    <Chart series={found.series} unit="count" colors={["bad", "warn"]} onzoom={filterBy} onpick={(label) => filterBy({ level: label === "Errors" ? "error" : "warn" })} />
  </div>
  <div class="card found-lines">
    {#each found.lines as l, i (`${keyOf(l)} ${i}`)}
      <div class="log-line lvl-{l.level || 'unknown'}" class:on={address.query.line === l.time}>
        <time datetime={l.time} title={l.time}>{fmtLogTime(l.time)}</time>
        <span class="log-lvl">{l.level.toUpperCase()}</span>
        <button class="log-msg" aria-expanded={open === keyOf(l)} onclick={() => (open = open === keyOf(l) ? null : keyOf(l))}>{#each highlight(l.text, q) as part}{#if part.hit}<mark>{part.text}</mark>{:else}{part.text}{/if}{/each}</button>
      </div>
      {#if open === keyOf(l)}
        <div class="log-detail">
          <a class="button" href={around(l)}>Lines around it →</a>
          <dl>
            <dt>from</dt><dd>{l.source}</dd>
            {#each Object.entries(l.fields) as [name, value]}<dt>{name}</dt><dd>{value}</dd>{/each}
          </dl>
        </div>
      {/if}
    {:else}
      <p class="muted small log-empty">No lines match these filters.</p>
    {/each}
  </div>
  <p class="muted small">{found.more ? `The newest ${plural(found.lines.length, "line")}. Search, or drag over the graph, to see older ones.` : `${plural(found.lines.length, "line")}, newest first.`}</p>
{/if}
