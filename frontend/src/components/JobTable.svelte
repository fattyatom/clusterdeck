<script>
  import { post } from "../lib/api.js";
  import { fmtAgo } from "../lib/format.js";
  import { confirmAction } from "../lib/notify.svelte.js";
  import { severity } from "../lib/sort.js";
  import Badge from "./Badge.svelte";
  import DataTable from "./DataTable.svelte";

  let { jobs, reload } = $props();
  const kind = (j) => (j.role === "backup" ? "backup" : "restore check");
  const head = [
    { title: "Job", by: (j) => `${j.namespace}/${j.name}` },
    { title: "Kind", by: kind },
    "Schedule",
    { title: "Health", by: (j) => severity(j.status) },
    { title: "Last success", by: (j) => j.lastSuccess },
    { title: "Next run", by: (j) => j.nextRun },
    "Recent",
    "",
  ];

  async function runNow(j) {
    const ran = await confirmAction({
      title: "Run now",
      text: `Run ${j.namespace}/${j.name} now?`,
      label: "Run now",
      run: () => post(`/api/cronjobs/${j.namespace}/${j.name}/run`),
    });
    if (ran !== null) reload();
  }
</script>

<DataTable name="jobs" {head} rows={jobs}>
  {#snippet children(rows)}{#each rows as j (j.namespace + "/" + j.name)}
    <tr>
      <td><div class="mono">{j.namespace}/{j.name}</div>{#if j.description}<div class="small muted">{j.description}</div>{/if}</td>
      <td>{kind(j)}</td>
      <td class="mono">{j.schedule}{j.timeZone ? ` (${j.timeZone})` : ""}</td>
      <td><Badge status={j.status} /></td>
      <td>{fmtAgo(j.lastSuccess)}</td>
      <td>{j.nextRun ? fmtAgo(j.nextRun) : "–"}</td>
      <td><span class="dots" title="newest first">{#each j.recent as r (r.name)}<span class="dot {r.status.tone}" title="{r.name}: {r.status.text}{r.manual ? ' (manual)' : ''}"></span>{/each}</span></td>
      <td>{#if j.canAct}<button onclick={() => runNow(j)}>Run now</button>{/if}</td>
    </tr>
  {/each}{/snippet}
</DataTable>
