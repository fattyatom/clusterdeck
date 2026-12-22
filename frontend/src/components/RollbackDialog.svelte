<script>
  import { api, post } from "../lib/api.js";
  import { planText, rollbackRequest } from "../lib/releases.js";
  import ActionDialog from "./ActionDialog.svelte";

  let { open = $bindable(false), id = "", done } = $props();
  let plan = $state(null);
  let error = $state("");
  let withData = $state(false);
  let confirmText = $state("");
  const path = $derived(`/api/releases/${encodeURIComponent(id)}/rollback`);
  const restore = $derived(plan?.kind === "restore");
  const title = $derived(restore ? "Restore data" : "Roll back");
  const text = $derived(plan ? planText(plan, withData) : null);
  const ready = $derived(!!plan && confirmText === plan.confirm);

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

  const run = () => post(path, rollbackRequest(plan, withData, confirmText));
</script>

<ActionDialog
  bind:open
  {title}
  subtitle={id}
  label={title}
  working={restore ? "Restoring…" : "Rolling back…"}
  note="Working in git. This takes a few seconds and carries on if you leave this page."
  {ready}
  {run}
  onsettled={() => done?.()}
>
  {#if error}
    <p class="err">{error}</p>
  {:else if !plan}
    <p class="muted">Loading…</p>
  {:else}
    <div id="rollback-form">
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
    </div>
  {/if}
</ActionDialog>
