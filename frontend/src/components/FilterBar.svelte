<script>
  import { address, filterBy } from "../lib/address.svelte.js";
  import { inTrouble } from "../lib/filter.js";

  // The filters of a list, kept in the address. Each of choices is a field with
  // the values it can have: { platform: ["Kubernetes", "Docker"] }.
  let { label, items, choices = {} } = $props();
  const query = $derived(address.query);
  const trouble = $derived(query.state === "trouble");
</script>

<div class="filter">
  <input type="search" placeholder="{label}…" aria-label={label} value={query.q ?? ""} oninput={(e) => filterBy({ q: e.currentTarget.value }, { typing: true })} />
  <span class="segmented"><button class:on={trouble} aria-pressed={trouble} onclick={() => filterBy({ state: trouble ? "" : "trouble" })}>In trouble ({items.filter(inTrouble).length})</button></span>
  {#each Object.entries(choices) as [field, values] (field)}
    <span class="segmented" role="group" aria-label={field}>
      {#each values as v (v)}
        <button class:on={query[field] === v} aria-pressed={query[field] === v} onclick={() => filterBy({ [field]: query[field] === v ? "" : v })}>{v}</button>
      {/each}
    </span>
  {/each}
</div>
