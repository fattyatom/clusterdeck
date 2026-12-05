<script>
  import { post } from "../lib/api.js";
  import { fmtAgo, fmtAge, rolloutsHref, shortRev, tone } from "../lib/format.js";
  import { canAct, envLabel, podState } from "../lib/catalog.js";
  import { act, ask, show } from "../lib/notify.svelte.js";
  import Badge from "../components/Badge.svelte";
  import DataTable from "../components/DataTable.svelte";
  import LogViewer from "../components/LogViewer.svelte";
  import RestoreDialog from "../components/RestoreDialog.svelte";

  let { config, env, group, twins = [], reload } = $props();

  let busy = $state(false);
  const actionable = $derived(group.namespaces.some((ns) => canAct(config, ns)));
  const restartable = $derived(group.apps.flatMap((a) => a.workloads.map((w) => ({ ns: a.namespace, w }))).filter((x) => canAct(config, x.ns)));

  async function run(label, fn) {
    busy = true;
    const ok = await act(label, fn);
    busy = false;
    reload();
    return ok;
  }

  async function sync(s, ns) {
    if (await ask("Deploy", `Sync Argo CD application ${s.application} to its target revision? This applies what is in git now to ${ns}.`, "Sync now")) {
      run("Deploy", () => post(`/api/argo/${encodeURIComponent(s.namespace)}/${encodeURIComponent(s.application)}/sync`));
    }
  }

  async function restartWorkload(ns, w) {
    if (await ask("Rolling restart", `Restart ${w.kind.toLowerCase()}/${w.name} in ${ns}? Pods are replaced one by one.`, "Restart")) {
      run("Rolling restart", () => post(`/api/workloads/${ns}/${w.kind.toLowerCase()}/${w.name}/restart`));
    }
  }

  async function restartPod(ns, p) {
    if (await ask("Restart pod", `Delete pod ${ns}/${p.name}? Its controller starts a replacement.`, "Restart pod")) {
      run("Restart pod", () => post(`/api/pods/${ns}/${p.name}/restart`));
    }
  }

  async function restartAll() {
    const names = restartable.map((x) => `${x.w.kind.toLowerCase()}/${x.w.name}`).join(", ");
    if (!(await ask("Restart app", `Rolling restart of every workload in ${group.key} (${envLabel(env)}): ${names}?`, "Restart all"))) return;
    busy = true;
    const lines = [];
    let failed = false;
    for (const { ns, w } of restartable) {
      try {
        const out = await post(`/api/workloads/${ns}/${w.kind.toLowerCase()}/${w.name}/restart`);
        lines.push(`${ns}: ${out.result}`);
      } catch (e) {
        failed = true;
        lines.push(`${ns}: ${w.kind.toLowerCase()}/${w.name} failed: ${e.message}`);
      }
    }
    busy = false;
    show(failed ? "Restart app: some workloads failed" : "Restart app", lines.join("\n"), failed ? "bad" : "good");
    reload();
  }

  async function runNow(j) {
    if (await ask("Run backup now", `Run ${j.namespace}/${j.name} now?`, "Run now")) run("Run now", () => post(`/api/cronjobs/${j.namespace}/${j.name}/run`));
  }

  let logsOpen = $state(false);
  let logTarget = $state({ namespace: "", pod: "", containers: [] });
  let logContainer = $state("");
  function logs(ns, p, container) {
    logTarget = { namespace: ns, pod: p.name, containers: p.containers };
    logContainer = container;
    logsOpen = true;
  }

  let restoreOpen = $state(false);
  let restoreTemplate = $state(null);
  function openRestore(t) {
    restoreTemplate = t;
    restoreOpen = true;
  }

  const podTone = (p) => (p.reason && p.reason !== "Terminating" ? "bad" : !p.ready ? "warn" : "good");
  const argoNs = (s) => group.apps.find((a) => a.argo.some((x) => x.application === s.application))?.namespace ?? group.namespaces[0];
</script>

<header class="app-head">
  <div class="app-title">
    <h2>{group.key}</h2>
    <span class="tag env-{env}">{envLabel(env)}</span>
    <Badge status={group.unhealthy ? "failed" : "ok"} label={group.unhealthy ? `${group.unhealthy} unhealthy` : "healthy"} />
    {#if group.backup}<Badge status={group.backup} label="backups {group.backup}" />{/if}
  </div>
  <div class="small muted">
    namespace{group.namespaces.length > 1 ? "s" : ""} <span class="mono">{group.namespaces.join(", ")}</span>
    · {group.ready}/{group.desired} ready · {group.pods} pod{group.pods === 1 ? "" : "s"} {#if group.restarts} · <span class="warn">{group.restarts} restarts</span>{/if}
    {#each twins as t}
      · <a href={t.href}>{t.label} →</a>
    {/each}
  </div>
  <div class="toolbar">
    {#if actionable}
      {#each group.argo as s (s.namespace + s.application)}
        <button class="primary" disabled={busy || s.operationPhase === "Running"} onclick={() => sync(s, argoNs(s))} title="Argo CD sync of {s.application}">{s.operationPhase === "Running" ? "Deploying…" : group.argo.length > 1 ? `Deploy ${s.application}` : "Deploy (sync)"}</button>
      {/each}
      {#if restartable.length}<button disabled={busy} onclick={restartAll}>Restart all</button>{/if}
    {/if}
    <button disabled={busy} onclick={reload}>Refresh</button>
  </div>
  {#if !config.actionsEnabled}
    <p class="small muted">Actions are off for this clusterdeck install or user, so this page is read-only.</p>
  {:else if !actionable}
    <p class="small muted">Actions are not enabled in {group.namespaces.join(", ")}, so this page is read-only here.</p>
  {/if}
</header>

<section class="panel">
  <h3>Deployment</h3>
  {#if group.argo.length}
    <DataTable head={["Argo CD application", "Sync", "Health", "Revision", "Last operation"]}>
      {#each group.argo as s (s.namespace + s.application)}
        <tr>
          <td class="mono">{s.application}</td>
          <td><Badge status={s.sync || "unknown"} /></td>
          <td><Badge status={s.health || "unknown"} /></td>
          <td class="mono">{shortRev(s.revision)}</td>
          <td>{#if s.operationPhase}<Badge status={s.operationPhase === "Succeeded" ? "ok" : s.operationPhase === "Running" ? "running" : s.operationPhase === "Failed" || s.operationPhase === "Error" ? "failed" : "unknown"} label={s.operationPhase} />{:else}–{/if}</td>
        </tr>
      {/each}
    </DataTable>
    {#if actionable}<p class="small muted">Deploy asks Argo CD to sync to the revision its application tracks. It never prunes; with auto-sync on it mostly picks up a new commit sooner.</p>{/if}
  {:else}
    <p class="small muted">Not managed by Argo CD. Restart rolls the pods onto the current spec.</p>
  {/if}
  <div class="actions">
    {#each group.apps.filter((a) => a.workloads.some((w) => w.kind === "Deployment")) as a (a.namespace + a.name)}
      <a class="button" href={rolloutsHref(a.namespace, a.name)}>Rollouts: {a.name} →</a>
    {/each}
  </div>
</section>

<section class="panel">
  <h3>Containers</h3>
  {#each group.apps as a (a.namespace + "/" + a.name)}
    {#each a.workloads as w (w.kind + w.name)}
      <div class="wl">
        <div class="wl-head">
          <span class="dot {w.ready < w.desired ? 'bad' : 'good'}" aria-hidden="true"></span>
          <span class="mono wl-name" title="{a.namespace}/{w.kind.toLowerCase()}/{w.name}">{w.kind.toLowerCase()}/{w.name}</span>
          {#if group.namespaces.length > 1}<span class="small muted mono">{a.namespace}</span>{/if}
          <span class={w.ready < w.desired ? "bad small" : "muted small"}>{w.ready}/{w.desired} ready</span>
          <span class="spacer"></span>
          {#if canAct(config, a.namespace)}<button disabled={busy} onclick={() => restartWorkload(a.namespace, w)}>Rolling restart</button>{/if}
        </div>
        <div class="small muted mono clamp2" title={w.images.join("\n")}>{w.images.join(", ")}</div>
        {#if w.pods.length}
          <DataTable head={["Pod", "State", "Restarts", "Age", "Node", ""]}>
            {#each w.pods as p (p.name)}
              <tr>
                <td class="mono pod-name" title={p.name}>{p.name}</td>
                <td><span class="state {podTone(p)}"><span class="dot" aria-hidden="true"></span>{podState(p)}</span></td>
                <td class={p.restarts ? "warn" : "muted"}>{p.restarts}</td>
                <td class="nowrap">{fmtAge(p.started)}</td>
                <td class="mono small">{p.node || "–"}</td>
                <td>
                  <span class="actions nowrap">
                    {#each p.containers as c}
                      <button onclick={() => logs(a.namespace, p, c)}>{p.containers.length > 1 ? `Logs: ${c}` : "Logs"}</button>
                    {/each}
                    {#if canAct(config, a.namespace)}<button disabled={busy} onclick={() => restartPod(a.namespace, p)}>Restart</button>{/if}
                  </span>
                </td>
              </tr>
            {/each}
          </DataTable>
        {:else}
          <p class="small muted">No pods.</p>
        {/if}
      </div>
    {/each}
  {/each}
</section>

<section class="panel">
  <h3>Backups</h3>
  {#if group.jobs.length}
    <DataTable head={["Job", "Kind", "Schedule", "Health", "Last success", "Next run", "Recent", ""]}>
      {#each group.jobs as j (j.namespace + "/" + j.name)}
        <tr>
          <td><div class="mono">{j.name}</div>{#if j.description}<div class="small muted">{j.description}</div>{/if}</td>
          <td>{j.role === "backup" ? "backup" : "restore check"}</td>
          <td class="mono">{j.schedule}{j.timeZone ? ` (${j.timeZone})` : ""}</td>
          <td><Badge status={j.health} /></td>
          <td>{fmtAgo(j.lastSuccess)}</td>
          <td>{j.nextRun ? fmtAgo(j.nextRun) : "–"}</td>
          <td><span class="dots" title="newest first">{#each j.recent as r (r.name)}<span class="dot {tone(r.state)}" title="{r.name}: {r.state}{r.manual ? ' (manual)' : ''}"></span>{/each}</span></td>
          <td>{#if canAct(config, j.namespace)}<button disabled={busy} onclick={() => runNow(j)}>Run now</button>{/if}</td>
        </tr>
      {/each}
    </DataTable>
  {:else}
    <p class="small muted">No backup or restore-check CronJob in {group.namespaces.join(", ")}. Label one <span class="mono">clusterdeck.io/role=backup</span> to see it here.</p>
  {/if}
  {#if group.templates.length}
    <h4>Restore</h4>
    <DataTable head={["Template", "Parameters", ""]}>
      {#each group.templates as t (t.namespace + "/" + t.name)}
        <tr>
          <td><div class="mono">{t.name}</div>{#if t.description}<div class="small muted">{t.description}</div>{/if}{#if t.error}<div class="small err">{t.error}</div>{/if}</td>
          <td>{t.params.map((p) => p.name).join(", ") || "–"}</td>
          <td>{#if canAct(config, t.namespace) && !t.error}<button class="danger" onclick={() => openRestore(t)}>Restore…</button>{/if}</td>
        </tr>
      {/each}
    </DataTable>
  {/if}
</section>

<LogViewer bind:open={logsOpen} namespace={logTarget.namespace} pod={logTarget.pod} containers={logTarget.containers} bind:container={logContainer} />
<RestoreDialog bind:open={restoreOpen} template={restoreTemplate} />
