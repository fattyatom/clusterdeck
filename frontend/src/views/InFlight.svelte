<script>
  import { api } from "../lib/api.js";
  import { fmtAgo, tone, shortRev } from "../lib/format.js";
  import { fmtDuration, waitTone, waitText, change, changeTitle, shortTag, gates, rowKey } from "../lib/inflight.js";
  import DataTable from "../components/DataTable.svelte";

  let report = $state(null);
  let error = $state("");

  function load() {
    api("/api/inflight")
      .then((r) => {
        report = r;
        error = "";
      })
      .catch((e) => (error = e.message));
  }
  load();
  $effect(() => {
    const t = setInterval(load, 60000);
    return () => clearInterval(t);
  });
</script>

{#if error}<p class="err">{error}</p>
{:else if !report}<p class="muted">Loading…</p>
{:else}
  <h2>In flight</h2>
  {#each report.notices as n}<div class="callout warn small">{n}</div>{/each}
  {#if report.rows.length}
    <div class="inflight">
      <DataTable head={["App", "Env", "Kind", "Change", "Gates", "Argo CD", "Waiting on", "Since"]}>
        {#each report.rows as r (rowKey(r))}
          <tr>
            <td class="app">
              <div class="name" title={r.app}>{r.app}</div>
              {#if r.pr}<div class="small clamp2 clamp1" title={r.title}><a href={r.url} target="_blank" rel="noopener noreferrer">#{r.pr}</a>{#if r.title}{" "}<span class="muted">{shortTag(r.title)}</span>{/if}</div>{/if}
              {#each r.notes ?? [] as note}<div class="small warn clamp2 clamp1" title={note}>{note}</div>{/each}
            </td>
            <td>{r.env}</td>
            <td class="muted">{r.kind}</td>
            <td class="mono change" title={changeTitle(r)}>{#each change(r).split(" → ") as part, i}{#if i}{" → "}{/if}<span class="nowrap">{part}</span>{/each}</td>
            <td class="gates"><div class="chips">{#each gates(r) as g}<span class="badge {g.tone}" title={g.title}>{g.text}</span>{:else}<span class="muted">–</span>{/each}</div></td>
            <td class="argo-cell">
              {#if r.argo}
                <div class="chips" title={r.argo.application}>
                  <span class="badge {tone(r.argo.sync)}">{r.argo.sync || "–"}</span>
                  <span class="badge {tone(r.argo.health)}">{r.argo.health || "–"}</span>
                  <span class="mono muted">{shortRev(r.argo.revision)}</span>
                </div>
              {:else}<span class="muted">–</span>{/if}
            </td>
            <td><span class="badge {waitTone(r)}">{waitText(r)}</span></td>
            <td class="nowrap muted">{r.since ? fmtAgo(r.since) : "–"}</td>
          </tr>
        {/each}
      </DataTable>
    </div>
  {:else}
    <p class="muted">Nothing in flight: no open promotion or rollback pull requests, no watch windows, and every Argo CD application is synced and healthy.</p>
  {/if}
  <p class="small muted">Refreshed {fmtAgo(report.generated_at)}; the server caches for a minute. Soak {fmtDuration(report.soak_seconds)}, watch {fmtDuration(report.watch_seconds)}.</p>
{/if}
