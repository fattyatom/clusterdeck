<script>
  import { api } from "../lib/api.js";
  import { poll } from "../lib/poll.svelte.js";
  import WarningTable from "./WarningTable.svelte";

  // The warning events about something: path is where its API starts.
  let { path } = $props();
  const page = poll(() => api(`${path}/warnings`), { every: 30000 });
</script>

<section class="panel">
  <h3>Warnings</h3>
  {#if page.error}<p class="err">{page.error}</p>{/if}
  {#if page.data}<WarningTable warnings={page.data.warnings} />
  {:else if !page.error}<p class="muted">Loading…</p>{/if}
</section>
