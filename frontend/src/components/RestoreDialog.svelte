<script>
  import { post } from "../lib/api.js";
  import { act } from "../lib/notify.svelte.js";
  import Modal from "./Modal.svelte";

  let { open = $bindable(false), template = null } = $props();
  let values = $state({});
  let confirmText = $state("");
  const target = $derived(template ? `${template.namespace}/${template.name}` : "");

  $effect(() => {
    if (open && template) {
      values = Object.fromEntries(template.params.map((p) => [p.name, p.default]));
      confirmText = "";
    }
  });

  function run() {
    const t = template;
    const params = Object.fromEntries(Object.entries(values).filter(([, v]) => v !== ""));
    open = false;
    act("Restore", () => post(`/api/restores/${t.namespace}/${t.name}/run`, { confirm: confirmText, params }));
  }
</script>

<Modal bind:open title="Restore" subtitle={target} tone="bad">
  {#if template}
    <form id="restore-form" onsubmit={(e) => { e.preventDefault(); if (confirmText === target) run(); }}>
      <div class="callout bad">A restore usually overwrites live data. Read the template's description before running it.</div>
      {#if template.description}<p class="muted">{template.description}</p>{/if}
      {#if template.params.length}
        <fieldset class="fields">
          <legend>Parameters</legend>
          {#each template.params as p (p.name)}
            <label for="param-{p.name}">{p.name}</label>
            <input id="param-{p.name}" name={p.name} autocomplete="off" placeholder={p.default || "(template default)"} bind:value={values[p.name]} />
          {/each}
        </fieldset>
      {/if}
      <label for="restore-confirm">Type <strong class="mono">{target}</strong> to confirm</label>
      <input id="restore-confirm" autocomplete="off" placeholder={target} bind:value={confirmText} />
    </form>
  {/if}
  {#snippet footer()}
    <button type="button" onclick={() => (open = false)}>Cancel</button>
    <button type="submit" form="restore-form" class="danger solid" disabled={confirmText !== target}>Run restore</button>
  {/snippet}
</Modal>
