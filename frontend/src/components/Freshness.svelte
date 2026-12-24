<script>
  import { freshness } from "../lib/freshness.js";
  import { polls } from "../lib/poll.svelte.js";

  let now = $state(Date.now());
  const fresh = $derived(freshness(polls, now));

  $effect(() => {
    const timer = setInterval(() => (now = Date.now()), 1000);
    return () => clearInterval(timer);
  });
</script>

{#if fresh}<div class="fresh" class:warn={fresh.stale}>{fresh.text}</div>{/if}
