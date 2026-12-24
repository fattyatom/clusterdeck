<script>
  import { api } from "../lib/api.js";
  import { poll } from "../lib/poll.svelte.js";
  import { fmtAge, fmtBytes, fmtCores, containersHref, pct } from "../lib/format.js";
  import { severity } from "../lib/sort.js";
  import Badge from "./Badge.svelte";
  import DataTable from "./DataTable.svelte";
  import UsageBar from "./UsageBar.svelte";

  const page = poll(() => api("/api/machines"), { every: 60000 });
  const head = [
    { title: "Machine", by: (m) => m.name },
    { title: "Kind", by: (m) => m.kind },
    { title: "Runs on", by: (m) => m.on },
    { title: "Status", by: (m) => severity(m.status) },
    { title: "CPU", by: (m) => pct(m.cpuUsageMilli, m.cpuTotalMilli) },
    { title: "Memory", by: (m) => pct(m.memUsageBytes, m.memTotalBytes) },
    { title: "Disk", by: (m) => pct(m.diskUsageBytes, m.diskTotalBytes) },
    { title: "Up for", by: (m) => m.started && Date.now() - Date.parse(m.started) },
  ];
</script>

{#snippet usage(used, total, fmt)}
  <td>{#if total == null}–{:else}<span class="small nowrap">{fmt(used)} / {fmt(total)}</span><UsageBar {used} {total} />{/if}</td>
{/snippet}

{#if page.error || page.data?.length}<h2>Machines</h2>{/if}
{#if page.error}<p class="err">{page.error}</p>{/if}
{#if page.data?.length}
  <DataTable name="machines" {head} rows={page.data}>
    {#snippet children(rows)}{#each rows as m (m.kind + m.on + m.name)}
      <tr>
        <td class="mono">{m.name}</td>
        <td>{#if m.kind === "Docker host"}<a href={containersHref({ platform: "Docker" })}>{m.kind}</a>{:else}{m.kind}{/if}</td>
        <td class="mono">{m.on ?? "–"}</td>
        <td><Badge status={m.status} /></td>
        {@render usage(m.cpuUsageMilli, m.cpuTotalMilli, fmtCores)}
        {@render usage(m.memUsageBytes, m.memTotalBytes, fmtBytes)}
        {@render usage(m.diskUsageBytes, m.diskTotalBytes, fmtBytes)}
        <td>{fmtAge(m.started)}</td>
      </tr>
    {/each}{/snippet}
  </DataTable>
{/if}
