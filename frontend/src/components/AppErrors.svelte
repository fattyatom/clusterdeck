<script>
  import { api } from "../lib/api.js";
  import { fmtAgo, logsHref } from "../lib/format.js";
  import { poll } from "../lib/poll.svelte.js";
  import DismissTable from "./DismissTable.svelte";
  import ItemLink from "./ItemLink.svelte";

  // A week of logs takes seconds to count, so this asks seldom and says how old it is.
  const page = poll(() => api("/api/errors"), { every: 300000, aside: true });
  const spans = [["Past hour", "hour", "1h"], ["Past day", "day", "24h"], ["Past week", "week", "7d"]];
  const head = [
    { title: "App", by: (e) => e.name },
    { title: "Environment", by: (e) => e.env },
    ...spans.map(([title, span]) => ({ title, by: (e) => e[span] })),
    { title: "Latest", by: (e) => e.last },
  ];
</script>

<h2>Errors in the logs</h2>
{#if page.error}<p class="err">{page.error}</p>{/if}
{#if page.data}
  {#each page.data.notices as n}<div class="callout warn small">{n}</div>{/each}
  <DismissTable name="errors" {head} rows={page.data.errors} keyOf={(e) => `${e.env}/${e.name}`} timeOf={(e) => e.last} empty="No errors were found in the past week.">
    {#snippet cells(e)}
      <td><ItemLink owner={e.owner}>{e.name}</ItemLink>{#if !e.owner} <span class="small muted">not an app here</span>{/if}</td>
      <td>{e.env || "–"}</td>
      {#each spans as [title, span, range]}
        <td>{#if e[span] && !e.owner}{e[span]}{:else if e[span]}<a href={logsHref(e.owner.env, e.owner.group, { level: "error", range })} title="{title}: open these errors">{e[span]}</a>{:else}<span class="muted">0</span>{/if}</td>
      {/each}
      <td class="nowrap">{fmtAgo(e.last)}</td>
    {/snippet}
  </DismissTable>
{:else if !page.error}<p class="muted">Counting…</p>{/if}
