<script>
  // The one dialog for anything that changes something: it asks, stays open and
  // locked while the action runs, then shows the answer in the same place.
  import { onDestroy } from "svelte";
  import { settled } from "../lib/action.js";
  import { show } from "../lib/notify.svelte.js";
  import Modal from "./Modal.svelte";
  import Output from "./Output.svelte";

  let {
    open = $bindable(false),
    title,
    subtitle = "",
    size = "md",
    label, // the button that starts the action
    done = title, // what the answer is titled
    working = "Working…", // the button while the action runs
    note = "Working, waiting for the answer",
    ready = true,
    run,
    onsettled,
    oncancel,
    children,
  } = $props();
  const id = $props.id();
  let phase = $state("ask");
  let outcome = $state(null);
  let closeButton = $state();
  let gone = false;

  const running = $derived(phase === "running");

  onDestroy(() => (gone = true));

  $effect(() => closeButton?.focus());

  async function start() {
    if (!ready || phase !== "ask") return;
    phase = "running";
    const settle = onsettled;
    const out = await settled(done, run);
    if (gone) show(out.title, out.text, out.tone);
    else {
      outcome = out;
      phase = "done";
    }
    settle?.(out.ok);
  }

  function closed() {
    if (phase === "ask") oncancel?.();
    phase = "ask";
    outcome = null;
  }
</script>

<Modal bind:open title={outcome?.title ?? title} {subtitle} {size} tone={outcome?.tone ?? "bad"} locked={running} onclose={closed}>
  {#if outcome}
    <div role={outcome.ok ? undefined : "alert"}><Output text={outcome.text} /></div>
  {:else}
    <form id="{id}-form" inert={running} onsubmit={(e) => { e.preventDefault(); start(); }}>{@render children?.()}</form>
  {/if}
  {#snippet footer()}
    {#if outcome}
      <button class="primary" bind:this={closeButton} onclick={() => (open = false)}>Close</button>
    {:else}
      {#if running}<span class="muted small working" role="status"><span class="spinner" aria-hidden="true"></span>{note}</span>{/if}
      <button type="button" disabled={running} onclick={() => (open = false)}>Cancel</button>
      <button type="submit" form="{id}-form" class="danger solid" disabled={running || !ready}>{running ? working : label}</button>
    {/if}
  {/snippet}
</Modal>
