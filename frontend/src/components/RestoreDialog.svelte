<script>
  import { post } from "../lib/api.js";
  import ActionDialog from "./ActionDialog.svelte";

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
    const params = Object.fromEntries(Object.entries(values).filter(([, v]) => v !== ""));
    return post(`/api/restores/${target}/run`, { confirm: confirmText, params });
  }
</script>

<ActionDialog bind:open title="Restore" subtitle={target} label="Run restore" ready={confirmText === target} {run}>
  {#if template}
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
  {/if}
</ActionDialog>
