<script>
  import { api } from "../lib/api.js";
  import { poll } from "../lib/poll.svelte.js";
  import DataTable from "../components/DataTable.svelte";
  import JobTable from "../components/JobTable.svelte";
  import RestoreDialog from "../components/RestoreDialog.svelte";

  let restoreOpen = $state(false);
  let current = $state(null);

  const page = poll(async () => {
    const [jobs, templates] = await Promise.all([api("/api/backups"), api("/api/restores")]);
    return { jobs, templates };
  }, { every: 30000 });
  const jobs = $derived(page.data?.jobs);
  const templates = $derived(page.data?.templates);
  const error = $derived(page.error);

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
    <JobTable {jobs} reload={page.reload} />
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
          <td>{#if t.canAct}<button class="danger" onclick={() => openRestore(t)}>Restore…</button>{/if}</td>
        </tr>
      {/each}
    </DataTable>
  {:else}
    <p class="muted">No restore templates found.</p>
  {/if}
{/if}

<RestoreDialog bind:open={restoreOpen} template={current} />
