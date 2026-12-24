<script>
  import { address, filterBy } from "../lib/address.svelte.js";
  import { DEFAULT_RANGE, RANGES, timeOf } from "../lib/format.js";

  // The time a page is about, kept in the address: a range until now, or the
  // part that was zoomed in to.
  const time = $derived(timeOf(address.query));
  const unzoomed = { from: "", to: "" };
</script>

<span class="segmented" role="group" aria-label="Time range">
  {#each RANGES as r}
    <button class:on={r === time.range} aria-pressed={r === time.range} onclick={() => filterBy({ range: r === DEFAULT_RANGE ? "" : r, ...unzoomed })}>{r}</button>
  {/each}
</span>
{#if time.zoom}<span class="muted small">{time.text}</span><button class="small" onclick={() => filterBy(unzoomed)}>Reset zoom</button>{/if}
