<script>
  import { post } from "../lib/api.js";
  import { fmtAgo } from "../lib/format.js";
  import { confirmAction } from "../lib/notify.svelte.js";
  import { severity } from "../lib/sort.js";
  import { kindText, scheduleText } from "../lib/tasks.js";
  import Badge from "./Badge.svelte";
  import DataTable from "./DataTable.svelte";

  let { tasks, reload } = $props();
  const head = [
    { title: "Task", by: (t) => `${t.namespace}/${t.name}` },
    { title: "Kind", by: kindText },
    "Schedule",
    { title: "Health", by: (t) => severity(t.status) },
    { title: "Last run", by: (t) => t.lastRun },
    { title: "Last success", by: (t) => t.lastSuccess },
    { title: "Next run", by: (t) => t.nextRun },
    "",
  ];

  async function runNow(t) {
    const ran = await confirmAction({
      title: "Run now",
      text: `Run ${t.namespace}/${t.name} now?`,
      label: "Run now",
      run: () => post(`/api/cronjobs/${t.namespace}/${t.name}/run`),
    });
    if (ran !== null) reload();
  }
</script>

<DataTable name="tasks" {head} rows={tasks}>
  {#snippet children(rows)}{#each rows as t (`${t.platform} ${t.namespace}/${t.name}`)}
    <tr>
      <td><div class="mono">{t.namespace}/{t.name}</div>{#if t.description}<div class="small muted">{t.description}</div>{/if}</td>
      <td>{kindText(t)}<div class="small muted">{t.platform}</div></td>
      <td><span class="mono">{scheduleText(t)}</span>{#if t.scheduleError}<div class="small err">{t.scheduleError}</div>{/if}</td>
      <td><Badge status={t.status} /></td>
      <td class="nowrap">
        {t.lastRun ? fmtAgo(t.lastRun) : "–"}
        {#if t.recent.length}<div class="dots" title="newest first">{#each t.recent as r (r.name)}<span class="dot {r.status.tone}" title="{r.name}: {r.status.text}{r.manual ? ' (manual)' : ''}"></span>{/each}</div>{/if}
      </td>
      <td class="nowrap">{t.lastSuccess ? fmtAgo(t.lastSuccess) : "–"}</td>
      <td class="nowrap">{t.nextRun ? fmtAgo(t.nextRun) : "–"}</td>
      <td>{#if t.canAct}<button onclick={() => runNow(t)}>Run now</button>{/if}</td>
    </tr>
  {/each}{/snippet}
</DataTable>
