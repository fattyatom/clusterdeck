<script module>
  import { dismiss, isDismissed } from "../lib/dismiss.js";

  const KEY = "clusterdeck.dismissed";
  function stored() {
    try { return JSON.parse(localStorage.getItem(KEY)) ?? {}; } catch { return {}; }
  }
  // Kept in this browser only, so that nobody hides anything for someone else.
  const dismissed = $state({ keys: stored() });
  function keep(keys) {
    dismissed.keys = keys;
    try { localStorage.setItem(KEY, JSON.stringify(keys)); } catch {}
  }
</script>

<script>
  import DataTable from "./DataTable.svelte";

  // A list to sort, whose rows can be dismissed until they happen again: each
  // has a key, and a time when it last happened. cells draws one row.
  let { name, head, rows, keyOf, timeOf, empty, cells } = $props();
  const id = (row) => `${name} ${keyOf(row)}`;
  const gone = $derived(rows.filter((row) => isDismissed(dismissed.keys, id(row), timeOf(row))));
  const shown = $derived(rows.filter((row) => !gone.includes(row)));

  function restore() {
    const back = new Set(gone.map(id));
    keep(Object.fromEntries(Object.entries(dismissed.keys).filter(([key]) => !back.has(key))));
  }
</script>

{#if shown.length}
  <DataTable {name} head={[...head, ""]} rows={shown}>
    {#snippet children(sorted)}{#each sorted as row}
      <tr>{@render cells(row)}<td><button class="small" title="Hide this until it happens again. Only in this browser." onclick={() => keep(dismiss(dismissed.keys, id(row), timeOf(row)))}>Dismiss</button></td></tr>
    {/each}{/snippet}
  </DataTable>
{:else}<p class="muted">{gone.length ? "Nothing new." : empty}</p>{/if}
{#if gone.length}<p class="small muted">{gone.length} dismissed until {gone.length > 1 ? "they happen" : "it happens"} again · <button class="link" onclick={restore}>Show {gone.length > 1 ? "them" : "it"}</button></p>{/if}
