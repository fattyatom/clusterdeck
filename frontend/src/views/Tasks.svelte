<script>
  import { api } from "../lib/api.js";
  import { address, filterBy } from "../lib/address.svelte.js";
  import { poll } from "../lib/poll.svelte.js";
  import { filterTasks, inTrouble } from "../lib/tasks.js";
  import DataTable from "../components/DataTable.svelte";
  import RestoreDialog from "../components/RestoreDialog.svelte";
  import TaskTable from "../components/TaskTable.svelte";

  let restoreOpen = $state(false);
  let current = $state(null);

  const page = poll(async () => {
    const [{ tasks, notices }, templates] = await Promise.all([api("/api/tasks"), api("/api/restores")]);
    return { tasks, notices, templates };
  }, { every: 30000 });
  const tasks = $derived(page.data?.tasks);
  const q = $derived(address.query.q ?? "");
  const trouble = $derived(address.query.state === "trouble");
  const shown = $derived(filterTasks(tasks ?? [], address.query));
  const templates = $derived(page.data?.templates);
  const error = $derived(page.error);

  function openRestore(t) {
    current = t;
    restoreOpen = true;
  }
</script>

{#if error}<p class="err">{error}</p>{/if}
{#if !tasks}
  {#if !error}<p class="muted">Loading…</p>{/if}
{:else}
  <h2>Tasks</h2>
  {#each page.data.notices as n}<div class="callout warn small">{n}</div>{/each}
  {#if tasks.length}
    <div class="filter">
      <input type="search" placeholder="Filter tasks…" aria-label="Filter tasks" value={q} oninput={(e) => filterBy({ q: e.currentTarget.value }, { typing: true })} />
      <span class="segmented"><button class:on={trouble} aria-pressed={trouble} onclick={() => filterBy({ state: trouble ? "" : "trouble" })}>In trouble ({tasks.filter(inTrouble).length})</button></span>
    </div>
    {#if shown.length}<TaskTable tasks={shown} reload={page.reload} />
    {:else}<p class="muted">No task matches the filter.</p>{/if}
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
