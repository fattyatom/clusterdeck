<script>
  import { api } from "../lib/api.js";
  import { fmtAgo, shortRev } from "../lib/format.js";
  import { appRows, autoNote, jobText, scheduleText, serviceText, stacksText } from "../lib/docker.js";
  import Badge from "../components/Badge.svelte";
  import DataTable from "../components/DataTable.svelte";
  import StackRollbackDialog from "../components/StackRollbackDialog.svelte";

  let { config } = $props();
  let report = $state(null);
  let error = $state("");
  let rolling = $state("");
  let open = $state(false);
  const apps = $derived(appRows(report?.apps));
  const canRollBack = (stack) => config.actionsEnabled && !!report?.rollbacks?.includes(stack);

  async function load() {
    try {
      report = await api("/api/docker");
      error = "";
    } catch (e) {
      error = e.message;
    }
  }

  $effect(() => {
    if (!config.docker) return;
    load();
    const timer = setInterval(() => {
      if (document.visibilityState === "visible") load();
    }, 30000);
    return () => clearInterval(timer);
  });
</script>

<h2>Docker apps</h2>
{#if !config.docker}
  <p class="muted">No doco-cd is connected to this clusterdeck: set DOCO_CD_URL and DOCO_CD_API_KEY to show the apps it deploys.</p>
{:else}
  {#if error}<p class="err">{error}</p>{/if}
  {#if report}
    {#each report.notices as n}<div class="callout warn small">{n}</div>{/each}

    {#if apps.length}
      <DataTable head={["App", "Health", "Commit", "Deployed", "Services"]}>
        {#each apps as a (a.stack)}
          {@const auto = autoNote(report.auto?.[a.stack])}
          <tr aria-label={a.stack}>
            <td>
              {a.app}<div class="small muted">{a.env}</div>
              {#if canRollBack(a.stack)}<button class="small" onclick={() => { rolling = a.stack; open = true; }}>Roll back…</button>{/if}
            </td>
            <td>
              <Badge status={a.health} />
              {#if a.failedRun}<div class="small err">Last deployment failed {fmtAgo(a.failedRun.createdAt)}: {a.failedRun.reason}</div>{/if}
              {#if auto}<div class="small muted">{auto}</div>{/if}
            </td>
            <td class="mono">{shortRev(a.revision)}</td>
            <td class="nowrap muted">{a.deployedAt ? fmtAgo(a.deployedAt) : "–"}</td>
            <td class="small">{#each a.services as s (s.container)}<div title={s.image}><span class="mono">{s.name}</span> <span class="muted">{serviceText(s)}</span></div>{/each}</td>
          </tr>
        {/each}
      </DataTable>
    {:else if report.apps}
      <p class="muted">doco-cd manages no apps.</p>
    {/if}

    {#if report.jobs?.length}
      <h2>Scheduled jobs</h2>
      <DataTable head={["Job", "Schedule", "Last result", "Last run", "Next run"]}>
        {#each report.jobs as j (j.stack + "/" + j.name)}
          <tr aria-label="{j.stack}/{j.name}">
            <td class="mono">{j.stack}/{j.name}</td>
            <td><span class="mono">{scheduleText(j)}</span>{#if j.scheduleError}<div class="small err">{j.scheduleError}</div>{/if}</td>
            <td><Badge status={j.result} label={jobText(j)} /></td>
            <td class="nowrap muted">{j.lastRunAt ? fmtAgo(j.lastRunAt) : "–"}</td>
            <td class="nowrap muted">{j.nextRunAt ? fmtAgo(j.nextRunAt) : "–"}</td>
          </tr>
        {/each}
      </DataTable>
    {/if}

    {#if report.runs?.length}
      <h2>Deployment runs</h2>
      <DataTable head={["Status", "Trigger", "Stacks", "Reason", "When"]}>
        {#each report.runs as r (r.id)}
          <tr aria-label={r.id}>
            <td><Badge status={r.status} /></td>
            <td>{r.trigger}<div class="small muted">{r.repository} {r.ref}</div></td>
            <td>{stacksText(r)}</td>
            <td class="small">{r.reason}</td>
            <td class="nowrap muted">{fmtAgo(r.createdAt)}</td>
          </tr>
        {/each}
      </DataTable>
      <p class="small muted">The newest run and the last failed ones. doco-cd forgets its runs when it restarts.</p>
    {/if}
  {:else if !error}<p class="muted">Loading…</p>
  {/if}
{/if}

{#if rolling}<StackRollbackDialog bind:open stack={rolling} done={load} />{/if}
