<script>
  import { api, post } from "../lib/api.js";
  import { act } from "../lib/notify.svelte.js";
  import { planText, rollbackRequest } from "../lib/releases.js";
  import Modal from "./Modal.svelte";

  let { open = $bindable(false), id = "", done } = $props();
  let plan = $state(null);
  let error = $state("");
  let withData = $state(false);
  let confirmText = $state("");
  const path = $derived(`/api/releases/${encodeURIComponent(id)}/rollback`);
  const restore = $derived(plan?.kind === "restore");
  const title = $derived(restore ? "Restore data" : "Roll back");
  const text = $derived(plan ? planText(plan, withData) : null);
  const ready = $derived(plan && confirmText === plan.confirm);

  $effect(() => {
    if (!open) return;
    let current = true;
    plan = null;
    error = confirmText = "";
    api(path).then(
      (p) => {
        if (!current) return;
        withData = p.withData;
        plan = p;
      },
      (e) => current && (error = e.message),
    );
    return () => (current = false);
  });

  async function run() {
    const body = rollbackRequest(plan, withData, confirmText);
    const label = title;
    const to = path;
    open = false;
    await act(label, () => post(to, body));
    done?.();
  }
</script>

<Modal bind:open {title} subtitle={id} tone="bad">
  {#if error}
    <p class="err">{error}</p>
  {:else if !plan}
    <p class="muted">Loading…</p>
  {:else}
    <form id="rollback-form" onsubmit={(e) => { e.preventDefault(); if (ready) run(); }}>
      <p>{text.change}</p>
      {#if !restore && plan.to.images?.length}<p class="small muted mono">{plan.to.images.join(", ")}</p>{/if}
      {#if text.caution}<div class="callout warn">{text.caution}</div>{/if}
      {#if plan.snapshot && !restore}
        <label class="check"><input type="checkbox" bind:checked={withData} /> Also restore the data from before this release</label>
      {/if}
      {#if text.loss}<div class="callout bad"><strong>{text.loss}</strong></div>{/if}
      <p>{text.data}</p>
      <p class="muted">clusterdeck opens a pull request in git and merges it right away. Argo CD then applies it.</p>
      <label for="rollback-confirm">Type <strong class="mono">{plan.confirm}</strong> to confirm</label>
      <input id="rollback-confirm" autocomplete="off" placeholder={plan.confirm} bind:value={confirmText} />
    </form>
  {/if}
  {#snippet footer()}
    <button type="button" onclick={() => (open = false)}>Cancel</button>
    <button type="submit" form="rollback-form" class="danger solid" disabled={!ready}>{title}</button>
  {/snippet}
</Modal>
