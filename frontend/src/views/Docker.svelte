<script>
  import { api } from "../lib/api.js";
  import { poll } from "../lib/poll.svelte.js";
  import { fmtAgo, shortRev } from "../lib/format.js";
  import { appRows, autoNote, scheduleText, stacksText } from "../lib/docker.js";
  import { severity } from "../lib/sort.js";
  import Badge from "../components/Badge.svelte";
  import DataTable from "../components/DataTable.svelte";
  import StackRollbackDialog from "../components/StackRollbackDialog.svelte";

  let { config } = $props();
  const page = poll(() => (config.docker ? api("/api/docker") : null), { every: 30000 });
  const report = $derived(page.data);
  const error = $derived(page.error);
  let rolling = $state("");
  let open = $state(false);
  const apps = $derived(appRows(report?.apps));
  const appHead = [
    { title: "App", by: (a) => a.app },
    { title: "Health", by: (a) => severity(a.status) },
    "Commit",
    { title: "Deployed", by: (a) => a.deployedAt },
    "Services",
  ];
  const jobHead = [
    { title: "Job", by: (j) => `${j.stack}/${j.name}` },
    "Schedule",
    { title: "Last result", by: (j) => severity(j.status) },
    { title: "Last run", by: (j) => j.lastRunAt },
    { title: "Next run", by: (j) => j.nextRunAt },
  ];
  const runHead = [
    { title: "Status", by: (r) => severity(r.state) },
    { title: "Trigger", by: (r) => r.trigger },
    { title: "Stacks", by: stacksText },
    "Reason",
    { title: "When", by: (r) => r.createdAt },
  ];
  const canRollBack = (stack) => config.actionsEnabled && !!report?.rollbacks?.includes(stack);
</script>

<h2>Docker apps</h2>
{#if !config.docker}
  <p class="muted">No doco-cd is connected to this clusterdeck: set DOCO_CD_URL and DOCO_CD_API_KEY to show the apps it deploys.</p>
{:else}
  {#if error}<p class="err">{error}</p>{/if}
  {#if report}
    {#each report.notices as n}<div class="callout warn small">{n}</div>{/each}

    {#if apps.length}
      <DataTable name="apps" head={appHead} rows={apps}>
        {#snippet children(rows)}{#each rows as a (a.stack)}
          {@const auto = autoNote(report.auto?.[a.stack])}
          <tr aria-label={a.stack}>
            <td>
              {a.app}<div class="small muted">{a.env}</div>
              {#if canRollBack(a.stack)}<button class="small" onclick={() => { rolling = a.stack; open = true; }}>Roll back…</button>{/if}
            </td>
            <td>
              <Badge status={a.status} />
              {#if a.failedRun}<div class="small err">Last deployment failed {fmtAgo(a.failedRun.createdAt)}: {a.failedRun.reason}</div>{/if}
              {#if auto}<div class="small muted">{auto}</div>{/if}
            </td>
            <td class="mono">{shortRev(a.revision)}</td>
            <td class="nowrap muted">{a.deployedAt ? fmtAgo(a.deployedAt) : "–"}</td>
            <td class="small">{#each a.services as s (s.container)}<div title={s.image}><span class="mono">{s.name}</span> <span class="muted">{s.status.text}</span></div>{/each}</td>
          </tr>
        {/each}{/snippet}
      </DataTable>
    {:else if report.apps}
      <p class="muted">doco-cd manages no apps.</p>
    {/if}

    {#if report.jobs?.length}
      <h2>Scheduled jobs</h2>
      <DataTable name="jobs" head={jobHead} rows={report.jobs}>
        {#snippet children(rows)}{#each rows as j (j.stack + "/" + j.name)}
          <tr aria-label="{j.stack}/{j.name}">
            <td class="mono">{j.stack}/{j.name}</td>
            <td><span class="mono">{scheduleText(j)}</span>{#if j.scheduleError}<div class="small err">{j.scheduleError}</div>{/if}</td>
            <td><Badge status={j.status} /></td>
            <td class="nowrap muted">{j.lastRunAt ? fmtAgo(j.lastRunAt) : "–"}</td>
            <td class="nowrap muted">{j.nextRunAt ? fmtAgo(j.nextRunAt) : "–"}</td>
          </tr>
        {/each}{/snippet}
      </DataTable>
    {/if}

    {#if report.runs?.length}
      <h2>Deployment runs</h2>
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
    {/if}
  {:else if !error}<p class="muted">Loading…</p>
  {/if}
{/if}

{#if rolling}<StackRollbackDialog bind:open stack={rolling} done={page.reload} />{/if}
