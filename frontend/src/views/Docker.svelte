<script>
  import { api } from "../lib/api.js";
  import { poll } from "../lib/poll.svelte.js";
  import { fmtAgo } from "../lib/format.js";
  import { stacksText } from "../lib/docker.js";
  import { severity } from "../lib/sort.js";
  import Badge from "../components/Badge.svelte";
  import DataTable from "../components/DataTable.svelte";

  let { config } = $props();
  const page = poll(() => (config.docker ? api("/api/docker") : null), { every: 30000 });
  const report = $derived(page.data);
  const error = $derived(page.error);
  const runHead = [
    { title: "Status", by: (r) => severity(r.state) },
    { title: "Trigger", by: (r) => r.trigger },
    { title: "Stacks", by: stacksText },
    "Reason",
    { title: "When", by: (r) => r.createdAt },
  ];
</script>

<h2>Deployment runs</h2>
{#if !config.docker}
  <p class="muted">No doco-cd is connected to this clusterdeck: set DOCO_CD_URL and DOCO_CD_API_KEY to show what it deploys.</p>
{:else}
  {#if error}<p class="err">{error}</p>{/if}
  {#if report}
    {#each report.notices as n}<div class="callout warn small">{n}</div>{/each}

    {#if report.runs?.length}
      <DataTable name="runs" head={runHead} rows={report.runs}>
        {#snippet children(rows)}{#each rows as r (r.id)}
          <tr aria-label={r.id}>
            <td><Badge status={r.state} /></td>
            <td>{r.trigger}<div class="small muted">{r.repository} {r.ref}</div></td>
            <td>{stacksText(r)}</td>
            <td class="small">{r.reason}</td>
            <td class="nowrap muted">{fmtAgo(r.createdAt)}</td>
          </tr>
        {/each}{/snippet}
      </DataTable>
      <p class="small muted">The newest run and the last failed ones. doco-cd forgets its runs when it restarts.</p>
    {:else if report.runs}
      <p class="muted">doco-cd remembers no run.</p>
    {/if}
  {:else if !error}<p class="muted">Loading…</p>
  {/if}
{/if}

