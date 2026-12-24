<script>
  import { api, post } from "../lib/api.js";
  import { fmtAgo } from "../lib/format.js";
  import { confirmAction } from "../lib/notify.svelte.js";
  import { canAct } from "../lib/catalog.js";
  import Badge from "../components/Badge.svelte";
  import DataTable from "../components/DataTable.svelte";
  import RestoreDialog from "../components/RestoreDialog.svelte";

  let { config } = $props();
  let jobs = $state(null);
  let templates = $state([]);
  let error = $state("");

  let restoreOpen = $state(false);
  let current = $state(null);

  function load() {
    Promise.all([api("/api/backups"), api("/api/restores")])
      .then(([j, t]) => {
        jobs = j;
        templates = t;
        error = "";
      })
      .catch((e) => (error = e.message));
  }
  load();

  async function runNow(j) {
    const ran = await confirmAction({
      title: "Run now",
      text: `Run ${j.namespace}/${j.name} now?`,
      label: "Run now",
      run: () => post(`/api/cronjobs/${j.namespace}/${j.name}/run`),
    });
    if (ran !== null) load();
  }

  function openRestore(t) {
    current = t;
    restoreOpen = true;
  }
</script>

{#if error}<p class="err">{error}</p>{/if}
{#if !jobs}
  {#if !error}<p class="muted">Loading…</p>{/if}
{:else}
  <h2>Backups & restore checks</h2>
  {#if jobs.length}
    <DataTable head={["Job", "Kind", "Schedule", "Health", "Last success", "Next run", "Recent", ""]}>
      {#each jobs as j (j.namespace + "/" + j.name)}
        <tr>
          <td><div class="mono">{j.namespace}/{j.name}</div>{#if j.description}<div class="small muted">{j.description}</div>{/if}</td>
          <td>{j.role === "backup" ? "backup" : "restore check"}</td>
          <td class="mono">{j.schedule}{j.timeZone ? ` (${j.timeZone})` : ""}</td>
          <td><Badge status={j.status} /></td>
          <td>{fmtAgo(j.lastSuccess)}</td>
          <td>{j.nextRun ? fmtAgo(j.nextRun) : "–"}</td>
          <td><span class="dots" title="newest first">{#each j.recent as r (r.name)}<span class="dot {r.status.tone}" title="{r.name}: {r.status.text}{r.manual ? ' (manual)' : ''}"></span>{/each}</span></td>
          <td>{#if canAct(config, j.namespace)}<button onclick={() => runNow(j)}>Run now</button>{/if}</td>
        </tr>
      {/each}
    </DataTable>
  {:else}
    <p class="muted">No CronJobs carry the backup or restore-check label. See the README for the labels.</p>
  {/if}

  <h2>Restore</h2>
  {#if templates.length}
    <DataTable head={["Template", "App", "Parameters", ""]}>
      {#each templates as t (t.namespace + "/" + t.name)}
        <tr>
          <td>
            <div class="mono">{t.namespace}/{t.name}</div>
            {#if t.description}<div class="small muted">{t.description}</div>{/if}
            {#if t.error}<div class="small err">{t.error}</div>{/if}
          </td>
          <td>{t.app || "–"}</td>
          <td>{t.params.map((p) => p.name).join(", ") || "–"}</td>
          <td>{#if canAct(config, t.namespace) && !t.error}<button class="danger" onclick={() => openRestore(t)}>Restore…</button>{/if}</td>
        </tr>
      {/each}
    </DataTable>
  {:else}
    <p class="muted">No restore templates found.</p>
  {/if}
{/if}

<RestoreDialog bind:open={restoreOpen} template={current} />
