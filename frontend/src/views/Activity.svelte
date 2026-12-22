<script module>
  // Kept while the app is open, so coming back to this tab shows it at once.
  let last = null;
</script>

<script>
  import { api } from "../lib/api.js";
  import { fmtAgo, releasesHref, shortTag } from "../lib/format.js";
  import { activityDelay, pullsText } from "../lib/activity.js";
  import { activityItems } from "../lib/releases.js";
  import DataTable from "../components/DataTable.svelte";

  let { config } = $props();
  let data = $state(last);
  let error = $state("");
  const items = $derived(data ? activityItems(data) : []);

  async function load() {
    try {
      data = last = await api("/api/activity");
      error = "";
    } catch (e) {
      error = e.message;
    }
  }

  $effect(() => {
    if (!config.releases) return;
    let timer;
    let left = false;
    const next = () => {
      if (!left) timer = setTimeout(tick, activityDelay(last));
    };
    const tick = () => (document.visibilityState === "visible" ? load().then(next) : next());
    load().then(next);
    return () => {
      left = true;
      clearTimeout(timer);
    };
  });
</script>

<h2>Activity</h2>
{#if !config.releases}
  <p class="muted">Releases are not recorded on this clusterdeck: set RELEASES_ENV to turn them on.</p>
{:else}
  {#if error}<p class="err">{error}</p>{/if}
  {#if data}
    {#each data.notices as n}<div class="callout warn small">{n}</div>{/each}
    <p class="small muted" role="status">{pullsText(data)}</p>
    {#if items.length}
      <div class="activity">
        <DataTable head={["State", "App", "Change", "Detail", "When"]}>
          {#each items as i (i.key)}
            <tr aria-label={i.key}>
              <td class="nowrap release-state {i.tone}"><span aria-hidden="true">{i.icon}</span> {i.text}</td>
              <td>
                {#if i.application}<a href={releasesHref(i.application)}>{i.app}</a>{:else}{i.app}{/if}
                <div class="small muted">{i.env}{#if i.revision}{" "}<span class="mono">{i.revision}</span>{/if}</div>
              </td>
              <td>
                <span class="clamp2" title={i.change}>{shortTag(i.change) || "–"}</span>
                <div class="small muted">{#if i.pr}<a href={i.url} target="_blank" rel="noopener noreferrer">#{i.pr}</a>{/if} {#if i.by}merged by {i.by}{/if}</div>
              </td>
              <td class="small">
                {i.detail}
                {#each i.notes ?? [] as note}<div class="warn">{note}</div>{/each}
                {#if i.gates?.length}<div class="chips">{#each i.gates as g}<span class="badge {g.tone}" title={g.title}>{g.text}</span>{/each}</div>{/if}
              </td>
              <td class="nowrap muted">{i.at ? fmtAgo(i.at) : "–"}</td>
            </tr>
          {/each}
        </DataTable>
      </div>
    {:else if data.pullsAt || !data.refreshing}
      <p class="muted">Nothing has moved in the last day, and no pull request is waiting.</p>
    {/if}
    <p class="small muted">What is under way or in trouble, apps Argo CD has not synced or finds unhealthy, pull requests on their way, and everything released in the last day.</p>
  {:else if !error}<p class="muted">Loading…</p>
  {/if}
{/if}
