<script>
  import { api, post } from "../lib/api.js";
  import { BEFORE_UPDATE, STAY, dataWarning, defaultData, firstTarget, imagesText, mergeText, newerData, restores, rollbackBody, targetsOf, versionAt, versionName, versionNote } from "../lib/docker.js";
  import { fmtAgo, shortRev } from "../lib/format.js";
  import ActionDialog from "./ActionDialog.svelte";

  let { open = $bindable(false), stack = "", done } = $props();
  let versions = $state(null);
  let error = $state("");
  let to = $state("");
  let backups = $state(null);
  let backupsError = $state("");
  let backup = $state("");
  let confirmText = $state("");
  const path = $derived(`/api/docker/${encodeURIComponent(stack)}`);
  const targets = $derived(targetsOf(versions));
  const withData = $derived(!!versions?.[0]?.restores);
  const restorable = $derived(restores(versions, to));
  const body = $derived(versions && rollbackBody(versions, to, backup, confirmText));
  const warning = $derived(dataWarning(to, body?.backup));
  const newer = $derived(newerData(versions, to, backups, body?.backup));
  const target = $derived(targets.find((v) => v.revision === to));

  $effect(() => {
    if (!open) return;
    let current = true;
    versions = backups = null;
    error = backupsError = to = backup = confirmText = "";
    api(`${path}/versions`).then(
      (list) => {
        if (!current) return;
        versions = list;
        to = firstTarget(list) || (list[0]?.restores ? STAY : "");
        if (!list[0]?.restores) return;
        api(`${path}/backups`).then(
          (taken) => current && (backups = taken),
          (e) => current && (backupsError = e.message),
        );
      },
      (e) => current && (error = e.message),
    );
    return () => (current = false);
  });

  $effect(() => {
    backup = defaultData(versions, to);
  });

  const run = () => post(`${path}/rollback`, body);
</script>

<ActionDialog
  bind:open
  title="Roll back"
  subtitle={stack}
  label="Roll back"
  working="Rolling back…"
  note="Working in git. This takes a few seconds and carries on if you leave this page."
  ready={!!body && confirmText === stack}
  {run}
  onsettled={() => done?.()}
>
  {#if error}
    <p class="err">{error}</p>
  {:else if !versions}
    <p class="muted">Loading…</p>
  {:else if !targets.length && !withData}
    <p>There is no earlier version of {stack} in git.</p>
  {:else}
    <fieldset class="fields versions">
      <legend>Go back to</legend>
      {#if withData}
        <label>
          <input type="radio" name="version" value={STAY} bind:group={to} />
          <span>Stay on the current version <span class="muted small">and only bring back the data</span></span>
        </label>
      {/if}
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
    {#if withData}
      <fieldset class="fields versions">
        <legend>Data</legend>
        <label>
          <input type="radio" name="data" value="" bind:group={backup} />
          <span>Keep the data as it is now</span>
        </label>
        {#if target?.copiedAt}
          <label>
            <input type="radio" name="data" value={BEFORE_UPDATE} bind:group={backup} />
            <span>
              From just before this version was updated, {new Date(target.copiedAt).toLocaleString()} <span class="muted small">{fmtAgo(target.copiedAt)}</span>
              <span class="small muted mono">{versionName(versions, target)}</span>
            </span>
          </label>
        {/if}
        {#each backups ?? [] as b (b.id)}
          {@const from = versionAt(versions, b.at)}
          <label>
            <input type="radio" name="data" value={b.id} disabled={!restorable} bind:group={backup} />
            <span>
              Backup from {new Date(b.at).toLocaleString()} <span class="muted small">{fmtAgo(b.at)}</span>
              {#if from}<span class="small muted mono">{versionName(versions, from)}</span>{/if}
            </span>
          </label>
        {/each}
      </fieldset>
      {#if backupsError}<p class="err small">The backups could not be read: {backupsError}</p>
      {:else if !backups}<p class="muted small">Loading the backups…</p>
      {:else if !backups.length}<p class="muted small">doco-cd remembers no backup of this app. It forgets them when it restarts, so look again after the next one.</p>
      {:else if !restorable}<p class="muted small">That version can't restore a backup, so its data stays as it is.</p>{/if}
    {/if}
    {#if newer}<div class="callout warn">This backup is from a newer version, {newer}. The version you go back to may not be able to read it.</div>{/if}
    {#if warning}<div class="callout warn">{warning}</div>{/if}
    <p class="muted">{body ? mergeText(target) : withData ? "Pick an earlier version, a backup, or both." : "Pick an earlier version."}</p>
    <label for="stack-confirm">Type <strong class="mono">{stack}</strong> to confirm</label>
    <input id="stack-confirm" autocomplete="off" placeholder={stack} bind:value={confirmText} />
  {/if}
</ActionDialog>
