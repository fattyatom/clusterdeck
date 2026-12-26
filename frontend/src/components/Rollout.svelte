<script>
  import { post } from "../lib/api.js";
  import { fmtAgo, shortRev } from "../lib/format.js";
  import { confirmAction } from "../lib/notify.svelte.js";
  import Badge from "./Badge.svelte";
  import DataTable from "./DataTable.svelte";

  let { config, r } = $props();

  function rollbackPR(r, revision) {
    const src = r.manager.source;
    return confirmAction({
      title: "Open rollback PR",
      text: `Open a pull request that restores ${src.path} in ${src.repoURL} to ${shortRev(revision)}?`,
      label: "Open PR",
      done: "Rollback pull request",
      run: () => post(`/api/argo/${encodeURIComponent(r.manager.namespace)}/${encodeURIComponent(r.manager.application)}/rollback-pr`, { revision }),
    });
  }

  const icon = { done: "✓", active: "●", failed: "✕", pending: "○" };
  const canAct = $derived(config.actionsEnabled && r.rollback.allowed);
</script>

<section class="card rollout">
  <h3>
    <span class="mono">deployment/{r.name}</span>
    <span class="actions"><span class="muted small">revision {r.revision}</span><Badge status={r.status} /></span>
  </h3>

  {#if r.manager.kind === "argocd"}
    <div class="small muted">
      Argo CD <span class="mono">{r.manager.application}</span>
      · {r.manager.autoSync ? "auto-sync" : "manual sync"}{r.manager.selfHeal ? " · self-heal" : ""}
      · at <span class="mono">{shortRev(r.manager.syncRevision)}</span>
      {#if r.manager.source}<div class="mono">{r.manager.source.repoURL} · {r.manager.source.path} · {r.manager.source.targetRevision || "HEAD"}</div>{/if}
    </div>
  {:else}
    <div class="small muted">Not managed by Argo CD</div>
  {/if}

  <ol class="pipeline" aria-label="Rollout stages">
    {#each r.stages as s}
      <li class="stage {s.state}">
        <span class="stage-icon" aria-hidden="true">{icon[s.state]}</span>
        <span class="stage-name">{s.name}</span>
        <span class="stage-detail">{s.detail}</span>
      </li>
    {/each}
  </ol>
  {#if r.message}<p class="small muted">{r.message}</p>{/if}

  <div class="rollback-box">
    <div class="row">
      <strong>Rollback</strong>
      {#if canAct}<button class="danger" onclick={() => rollbackPR(r, r.manager.previousRevision)}>Open rollback PR to {shortRev(r.manager.previousRevision)}</button>{/if}
    </div>
    <p class="small {r.rollback.allowed ? "muted" : "warn"}">{r.rollback.reason}</p>
    {#if !config.actionsEnabled}<p class="small muted">Actions are off, so rollback is read-only here.</p>{/if}
  </div>

  <h4>Revisions</h4>
  <DataTable head={["Rev", "Image", "Created", "Pods"]}>
    {#each r.history as h (h.revision)}
      <tr class:current={h.current}>
        <td class="rev">{h.revision}{#if h.current}<Badge status={{ text: "current", tone: "good" }} />{/if}</td>
        <td class="mono small">{h.images.join(", ")}{#if h.changeCause}<div class="muted">{h.changeCause}</div>{/if}</td>
        <td>{fmtAgo(h.created)}</td>
        <td>{h.ready}/{h.replicas}</td>
      </tr>
    {/each}
  </DataTable>

  {#if r.manager.history.length}
    <h4>Argo CD syncs</h4>
    <DataTable head={["#", "Git revision", "Deployed", ""]}>
      {#each r.manager.history as s (s.id)}
        <tr class:current={s.revision === r.manager.syncRevision && s.id === r.manager.history[0].id}>
          <td>{s.id}</td>
          <td class="mono">{shortRev(s.revision)}</td>
          <td>{fmtAgo(s.deployedAt)}</td>
          <td>{#if canAct && s.revision && s.revision !== r.manager.syncRevision}<button onclick={() => rollbackPR(r, s.revision)}>Rollback PR to this</button>{/if}</td>
        </tr>
      {/each}
    </DataTable>
  {/if}
</section>
