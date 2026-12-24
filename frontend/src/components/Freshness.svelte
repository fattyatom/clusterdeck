<script>
  import { fmtAgo } from "../lib/format.js";
  import { polls } from "../lib/poll.svelte.js";

  let now = $state(Date.now());
  const at = $derived(polls.length ? Math.min(...polls.map((p) => p.at)) : 0);
  const failed = $derived(polls.some((p) => p.error));

  $effect(() => {
    const timer = setInterval(() => (now = Date.now()), 1000);
    return () => clearInterval(timer);
  });
</script>

{#if at}
  <div class="fresh" class:warn={failed}>{failed ? "not refreshing · " : ""}updated {fmtAgo(at, Math.max(now, at))}</div>
{/if}
