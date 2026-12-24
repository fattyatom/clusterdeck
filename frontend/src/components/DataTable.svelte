<script>
  import { address, filterBy } from "../lib/address.svelte.js";
  import { nextSort, readSort, sortRows } from "../lib/sort.js";

  // A list that can be sorted gives its rows and a name for the address, and
  // gets the rows back in order. See lib/sort.js for its columns.
  let { head, rows = [], name = "", children } = $props();
  const key = $derived(`sort-${name}`);
  const sort = $derived(readSort(head, address.query[key]));
  const sorted = $derived(sortRows(rows, sort));
</script>

<div class="table-wrap">
  <table>
    <thead>
      <tr>
        {#each head as h}
          {#if h.by}
            {@const on = sort?.column === h}
            <th aria-sort={on ? (sort.desc ? "descending" : "ascending") : undefined}>
              <button class="sort" onclick={() => filterBy({ [key]: nextSort(h, sort) })}>{h.title}<span aria-hidden="true">{on ? (sort.desc ? "↓" : "↑") : ""}</span></button>
            </th>
          {:else}<th>{h}</th>{/if}
        {/each}
      </tr>
    </thead>
    <tbody>{@render children(sorted)}</tbody>
  </table>
</div>
