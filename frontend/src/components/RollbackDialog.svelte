<script>
  // The one rollback dialog. path answers what can be chosen and takes the choice.
  import { api, post } from "../lib/api.js";
  import { fmtAgo } from "../lib/format.js";
  import ActionDialog from "./ActionDialog.svelte";

  let { open = $bindable(false), path = "", subject = "", done } = $props();
  let plan = $state(null);
  let error = $state("");
  let to = $state(null);
  let data = $state(null);
  let confirmText = $state("");
  const title = $derived(plan?.title ?? "Roll back");
  const version = $derived(plan?.versions.find((v) => v.id === to));
  const copy = $derived(version?.data.find((d) => d.id === data));

  $effect(() => {
    if (!open) return;
    let current = true;
    plan = to = data = null;
    error = confirmText = "";
    api(path).then(
      (p) => {
        if (!current) return;
        plan = p;
        to = p.versions.find((v) => v.chosen)?.id ?? null;
      },
      (e) => current && (error = e.message),
    );
    return () => (current = false);
  });

  $effect(() => {
    data = version?.data.find((d) => d.chosen)?.id ?? null;
  });

  const run = () => post(path, { from: plan.from, to, data, confirm: confirmText });
</script>

<ActionDialog
  bind:open
  {title}
  subtitle={subject}
  label={title}
  note="Working in git. This takes a few seconds and carries on if you leave this page."
  ready={!!copy && confirmText === plan.confirm}
  {run}
  onsettled={() => done?.()}
>
  {#if error}
    <p class="err">{error}</p>
  {:else if !plan}
    <p class="muted">Loading…</p>
  {:else}
    {#if plan.versions.length}
      <fieldset class="fields versions">
        <legend>Go back to</legend>
        {#each plan.versions as v (v.id)}
          <label>
            <input type="radio" name="version" value={v.id} disabled={v.blocked} bind:group={to} />
            <span>
              <span class:mono={v.id}>{v.name}</span> {v.title ?? ""} {#if v.at}<span class="muted small">{fmtAgo(v.at)}</span>{/if}
              {#if v.images?.length}<span class="line small muted mono">{v.images.join(", ")}</span>{/if}
              {#if v.note}<span class="line small">{v.note}</span>{/if}
            </span>
          </label>
        {/each}
      </fieldset>
    {/if}
    {#if version}
      <fieldset class="fields versions">
        <legend>Data</legend>
        {#each version.data as d (d.id)}
          <label>
            <input type="radio" name="data" value={d.id} bind:group={data} />
            <span>
              {d.name}{#if d.at}, {new Date(d.at).toLocaleString()} <span class="muted small">{fmtAgo(d.at)}</span>{/if}
              {#if d.version}<span class="line small muted mono">{d.version}</span>{/if}
            </span>
          </label>
        {/each}
      </fieldset>
      {#if version.dataNote}<p class="muted small">{version.dataNote}</p>{/if}
    {/if}
    {#if plan.note}<p class="muted small">{plan.note}</p>{/if}
    {#if version?.warning}<div class="callout warn">{version.warning}</div>{/if}
    {#each copy?.warnings ?? [] as w}<div class="callout warn">{w}</div>{/each}
    {#if plan.versions.length}
      <p class="muted">{copy ? version.merge : "Pick what to go back to."}</p>
      <label for="rollback-confirm">Type <strong class="mono">{plan.confirm}</strong> to confirm</label>
      <input id="rollback-confirm" autocomplete="off" placeholder={plan.confirm} bind:value={confirmText} />
    {/if}
  {/if}
</ActionDialog>
