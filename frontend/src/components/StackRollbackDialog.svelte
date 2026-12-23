<script>
  import { api, post } from "../lib/api.js";
  import { firstTarget, imagesText, mergeText, targetsOf, versionNote } from "../lib/docker.js";
  import { fmtAgo, shortRev } from "../lib/format.js";
  import ActionDialog from "./ActionDialog.svelte";

  let { open = $bindable(false), stack = "", done } = $props();
  let versions = $state(null);
  let error = $state("");
  let to = $state("");
  let confirmText = $state("");
  const path = $derived(`/api/docker/${encodeURIComponent(stack)}`);
  const targets = $derived(targetsOf(versions));
  const target = $derived(targets.find((v) => v.revision === to));

  $effect(() => {
    if (!open) return;
    let current = true;
    versions = null;
    error = to = confirmText = "";
    api(`${path}/versions`).then(
      (list) => {
        if (!current) return;
        versions = list;
        to = firstTarget(list);
      },
      (e) => current && (error = e.message),
    );
    return () => (current = false);
  });

  const run = () => post(`${path}/rollback`, { from: versions[0].revision, to, confirm: confirmText });
</script>

<ActionDialog
  bind:open
  title="Roll back"
  subtitle={stack}
  label="Roll back"
  working="Rolling back…"
  note="Working in git. This takes a few seconds and carries on if you leave this page."
  ready={!!target && confirmText === stack}
  {run}
  onsettled={() => done?.()}
>
  {#if error}
    <p class="err">{error}</p>
  {:else if !versions}
    <p class="muted">Loading…</p>
  {:else if !targets.length}
    <p>There is no earlier version of {stack} in git.</p>
  {:else}
    <fieldset class="fields versions">
      <legend>Go back to</legend>
      {#each targets as v (v.revision)}
        <label>
          <input type="radio" name="version" value={v.revision} disabled={!!v.blocked} bind:group={to} />
          <span>
            <span class="mono">{shortRev(v.revision)}</span> {v.title} <span class="muted small">{fmtAgo(v.at)}</span>
            {#if v.images?.length}<span class="small muted mono">{imagesText(v.images)}</span>{/if}
            {#if versionNote(v)}<span class="small">{versionNote(v)}</span>{/if}
          </span>
        </label>
      {/each}
    </fieldset>
    <div class="callout warn">Only the app's version and settings go back. Its data stays as it is now, and an older version may not be able to read data that a newer one changed.</div>
    {#if target}<p class="muted">{mergeText(target)}</p>{/if}
    <label for="stack-confirm">Type <strong class="mono">{stack}</strong> to confirm</label>
    <input id="stack-confirm" autocomplete="off" placeholder={stack} bind:value={confirmText} />
  {/if}
</ActionDialog>
