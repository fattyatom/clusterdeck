<script>
  import { api } from "../lib/api.js";
  import { canAct } from "../lib/catalog.js";
  import { fmtAgo } from "../lib/format.js";
  import { autoText, changeText, checkText, currentId, eventText, offerText, releasesPath, revisionLabel, signalIcon, stateOf } from "../lib/releases.js";
  import RollbackDialog from "./RollbackDialog.svelte";

  let { config, columns } = $props();
  let asking = $state({ open: false, id: "" });
  let list = $state(null);
  let error = $state("");
  const path = $derived(releasesPath(columns));
  const auto = $derived(autoText(columns, config.autoRollbackApps));

  async function load() {
    try {
      list = await api(path);
      error = "";
    } catch (e) {
      error = e.message;
    }
  }

  $effect(() => {
    path;
    load();
    const timer = setInterval(load, 10000);
    return () => clearInterval(timer);
  });
</script>

<section class="panel" aria-label="Releases">
  <h3>Releases</h3>
  {#if error}<p class="err small">{error}</p>{/if}
  {#if !list}
    {#if !error}<p class="muted">Loading…</p>{/if}
  {:else}
    {#each list.notices as n}<div class="callout warn small">{n}</div>{/each}
    {#if auto}<p class="small muted">{auto}</p>{/if}
    <div class="release-columns">
      {#each columns as c (c.id)}
        {@const releases = list.releases.filter((r) => c.applications.includes(r.application))}
        {@const current = currentId(releases)}
        <div>
          <h4>{c.label}</h4>
          {#if releases.length}
            <ul class="releases" aria-label="{c.label} releases">
              {#each releases as r (r.id)}
                {@const s = stateOf(r)}
                {@const offer = list.offers?.[r.id]}
                <li aria-label={r.id}>
                  <details>
                    <summary>
                      <span class="release-state {s.tone}"><span aria-hidden="true">{s.icon}</span> {s.text}</span>
                      <span class="mono">{revisionLabel(r.revision)}</span>
                      {#if r.id === current}<span class="badge good">current</span>{/if}
                      <span class="spacer"></span>
                      <span class="small muted nowrap">{fmtAgo(r.startedAt)}</span>
                      <span class="release-change small">{changeText(r.merged) || "merge not known"}</span>
                    </summary>
                    <ol class="timeline" aria-label="Timeline">
                      {#each r.events as e}
                        <li><span class="muted nowrap" title={e.at}>{fmtAgo(e.at)}</span> <strong>{eventText(e)}</strong> <span class="muted">by {e.actor}</span>{#if e.detail}<div class="small">{e.detail}</div>{/if}</li>
                      {/each}
                    </ol>
                    {#if r.check?.signals?.length}
                      <ul class="checks small" aria-label="Checks">
                        {#each r.check.signals as c}<li><span aria-hidden="true">{signalIcon(c)}</span> {c.name}: {c.detail}</li>{/each}
                      </ul>
                    {/if}
                    {#if r.images?.length}<p class="small muted mono">{r.images.join(", ")}</p>{/if}
                  </details>
                  <div class="small muted">
                    {#if r.merged?.pr}<a href={r.merged.url} target="_blank" rel="noopener noreferrer">#{r.merged.pr}</a>{/if}
                    {#if r.merged?.by}merged by {r.merged.by}{/if}
                  </div>
                  {#if r.state === "applied" && checkText(r.check)}<div class="small {s.tone}">{checkText(r.check)}</div>{/if}
                  {#if r.message}<div class="small {s.tone}">{r.message}</div>{/if}
                  {#if offer && canAct(config, offer.namespace)}
                    <button class="danger" onclick={() => (asking = { open: true, id: r.id })}>{offerText(offer)}</button>
                  {/if}
                </li>
              {/each}
            </ul>
          {:else}
            <p class="small muted">No releases recorded for {c.applications.join(", ")} yet.</p>
          {/if}
        </div>
      {/each}
    </div>
    <p class="small muted">Applied means Argo CD synced it and reports the app healthy. Checks then watch its logs and uptime for a while; "can't be verified" means they got no answer, not that something is wrong.</p>
  {/if}
</section>

<RollbackDialog bind:open={asking.open} id={asking.id} done={load} />
