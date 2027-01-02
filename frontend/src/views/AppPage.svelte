<script>
  import { post } from "../lib/api.js";
  import { appsHref, containerHref, fmtAgo, releasesHref, rolloutsHref, shortRev } from "../lib/format.js";
  import { argoNamespace, envLabel, plural, restartReport, restartTargets } from "../lib/catalog.js";
  import { confirmAction } from "../lib/notify.svelte.js";
  import { signalIcon } from "../lib/releases.js";
  import Badge from "../components/Badge.svelte";
  import ContainerTable from "../components/ContainerTable.svelte";
  import DataTable from "../components/DataTable.svelte";
  import FoundLogs from "../components/FoundLogs.svelte";
  import TaskTable from "../components/TaskTable.svelte";
  import RestoreDialog from "../components/RestoreDialog.svelte";
  import RollbackDialog from "../components/RollbackDialog.svelte";
  import Usage from "../components/Usage.svelte";
  import Warnings from "../components/Warnings.svelte";

  let { config, env, group, twins = [], reload } = $props();

  const apiPath = $derived(`/api/apps/${encodeURIComponent(env)}/${encodeURIComponent(group.key)}`);
  const restartable = $derived(restartTargets(group));
  const stacks = $derived(group.apps.filter((a) => a.stack));
  const onlyDocker = $derived(stacks.length === group.apps.length);
  let rolling = $state("");
  let rollbackOpen = $state(false);

  // A graph also has containers that are gone, whose page still has their logs.
  function openContainer(name) {
    const app = group.apps.find((a) => a.workloads.some((w) => w.pods.some((p) => p.name === name))) ?? group.apps[0];
    location.hash = containerHref(app.namespace, name);
  }

  async function confirm(spec) {
    if ((await confirmAction(spec)) !== null) reload();
  }

  const sync = (s, ns) =>
    confirm({
      title: "Deploy",
      text: `Sync Argo CD application ${s.application} to its target revision? This applies what is in git now to ${ns}.`,
      label: "Sync now",
      run: () => post(`/api/argo/${encodeURIComponent(s.namespace)}/${encodeURIComponent(s.application)}/sync`),
    });

  const restartWorkload = (ns, w) =>
    confirm({
      title: "Rolling restart",
      text: `Restart ${w.kind.toLowerCase()}/${w.name} in ${ns}? Pods are replaced one by one.`,
      label: "Restart",
      run: () => post(`/api/workloads/${ns}/${w.kind.toLowerCase()}/${w.name}/restart`),
    });

  function restartAll() {
    const targets = restartable;
    return confirm({
      title: "Restart app",
      text: `Rolling restart of every workload in ${group.key} (${envLabel(env)}): ${targets.map((t) => t.label).join(", ")}?`,
      label: "Restart all",
      run: async () => {
        const results = [];
        for (const t of targets) {
          try {
            results.push({ ...t, result: (await post(t.path)).result });
          } catch (e) {
            results.push({ ...t, error: e.message });
          }
        }
        return restartReport(results);
      },
    });
  }

  let restoreOpen = $state(false);
  let restoreTemplate = $state(null);
  function openRestore(t) {
    restoreTemplate = t;
    restoreOpen = true;
  }
</script>

<header class="app-head">
  <div class="app-title">
    <h2>{group.key}</h2>
    <span class="tag env-{env}">{envLabel(env)}</span>
    <Badge status={{ ...group.status, text: group.unhealthy ? `${group.unhealthy} unhealthy` : group.status.text }} />
    {#if group.backup}<Badge status={{ ...group.backup, text: `backups ${group.backup.text}` }} />{/if}
  </div>
  <div class="small muted">
    {onlyDocker ? "stack" : "namespace"}{group.namespaces.length > 1 ? "s" : ""} <span class="mono">{group.namespaces.join(", ")}</span>
    · {group.ready}/{group.desired} ready · {plural(group.pods, "container")} {#if group.restarts} · <span class="warn">{group.restarts} restarts</span>{/if}
    {#each twins as t}
      · <a href={t.href}>{t.label} →</a>
    {/each}
  </div>
  <div class="toolbar">
    {#if group.canAct}
      {#each group.argo as s (s.namespace + s.application)}
        <button class="primary" disabled={s.syncing} onclick={() => sync(s, argoNamespace(group, s))} title="Argo CD sync of {s.application}">{s.syncing ? "Deploying…" : group.argo.length > 1 ? `Deploy ${s.application}` : "Deploy (sync)"}</button>
      {/each}
      {#if restartable.length}<button onclick={restartAll}>Restart all</button>{/if}
    {/if}
    <button onclick={reload}>Refresh</button>
  </div>
  {#if !config.actionsEnabled}
    <p class="small muted">Actions are off for this clusterdeck install or user, so this page is read-only.</p>
  {:else if onlyDocker}
    <p class="small muted">doco-cd deploys this app from git. Its containers can't be restarted here.</p>
  {:else if !group.canAct}
    <p class="small muted">Actions are not enabled in {group.namespaces.join(", ")}, so this page is read-only here.</p>
  {/if}
</header>

<section class="panel">
  <h3>Containers</h3>
  {#each group.apps as a (`${a.namespace}/${a.name} ${!!a.stack}`)}
    {#each a.workloads as w (w.kind + w.name)}
      <div class="wl">
        <div class="wl-head">
          <span class="dot {w.status.tone}" aria-hidden="true"></span>
          <span class="mono wl-name" title="{a.namespace}/{w.kind.toLowerCase()}/{w.name}">{w.kind.toLowerCase()}/{w.name}</span>
          {#if group.namespaces.length > 1}<span class="small muted mono">{a.namespace}</span>{/if}
          <span class="small {w.status.tone === "good" ? "muted" : w.status.tone}">{w.status.text}</span>
          <span class="spacer"></span>
          {#if a.canAct}<button onclick={() => restartWorkload(a.namespace, w)}>Rolling restart</button>{/if}
        </div>
        <div class="small muted mono clamp2" title={w.images.join("\n")}>{w.images.join(", ")}</div>
        {#if w.pods.length}
          <ContainerTable containers={w.pods.map((p) => ({ ...p, namespace: a.namespace, canAct: a.canAct }))} {reload} />
        {:else}
          <p class="small muted">No {a.stack ? "containers" : "pods"}.</p>
        {/if}
      </div>
    {/each}
  {/each}
</section>

{#if !onlyDocker}<Warnings path={apiPath} />{/if}

{#if config.usage}<Usage path={apiPath} onpick={openContainer} />{/if}

{#if config.appLogs}<FoundLogs path={apiPath} here={appsHref(env, group.key)} />{/if}

<section class="panel">
  <h3>Deployment</h3>
  {#if group.argo.length}
    <DataTable head={["Argo CD application", "Sync", "Health", "Revision", "Last operation"]}>
      {#each group.argo as s (s.namespace + s.application)}
        <tr>
          <td class="mono">{s.application}</td>
          <td><Badge status={s.sync} /></td>
          <td><Badge status={s.health} /></td>
          <td class="mono">{shortRev(s.revision)}</td>
          <td>{#if s.operation}<Badge status={s.operation} />{:else}–{/if}</td>
        </tr>
      {/each}
    </DataTable>
    {#if group.canAct}<p class="small muted">Deploy asks Argo CD to sync to the revision its application tracks. It never prunes; with auto-sync on it mostly picks up a new commit sooner.</p>{/if}
  {/if}
  {#if stacks.length}
    <DataTable head={["Stack", "Health", "Commit", "Deployed", ""]}>
      {#each stacks as a (a.namespace)}
        {@const { status, revision, deployedAt, failed, check, auto, canRollBack } = a.stack}
        <tr aria-label={a.namespace}>
          <td class="mono">{a.namespace}</td>
          <td>
            <Badge {status} />
            {#if failed}<div class="small err">Last deployment failed {fmtAgo(failed.at)}: {failed.text}</div>{/if}
            {#if check}
              <details class="small">
                <summary><span class="release-state {check.status.tone}"><span aria-hidden="true">{check.icon}</span> {check.status.text}</span>{#if check.text}<span class="muted">: {check.text}</span>{/if}</summary>
                {#if check.signals.length}
                  <ul class="checks" aria-label="Checks">
                    {#each check.signals as c}<li><span aria-hidden="true">{signalIcon(c)}</span> {c.name}: {c.detail}</li>{/each}
                  </ul>
                {/if}
              </details>
            {/if}
            {#if auto}<div class="small muted">{auto.at ? `${fmtAgo(auto.at)}: ` : ""}{auto.text}</div>{/if}
          </td>
          <td class="mono">{shortRev(revision)}</td>
          <td class="nowrap">{deployedAt ? fmtAgo(deployedAt) : "–"}</td>
          <td>{#if canRollBack}<button onclick={() => { rolling = a.namespace; rollbackOpen = true; }}>Roll back…</button>{/if}</td>
        </tr>
      {/each}
    </DataTable>
  {:else if !group.argo.length}
    <p class="small muted">Not managed by Argo CD. Restart rolls the pods onto the current spec.</p>
  {/if}
  <div class="actions">
    {#each group.argo as s (s.namespace + s.application)}
      <a class="button" href={releasesHref(s.application)}>{group.argo.length > 1 ? `Releases: ${s.application} →` : "Releases →"}</a>
    {:else}
      {#each group.apps.filter((a) => a.workloads.some((w) => w.kind === "Deployment")) as a (a.namespace + a.name)}
        <a class="button" href={rolloutsHref(a.namespace, a.name)}>Rollouts: {a.name} →</a>
      {/each}
    {/each}
  </div>
</section>

<section class="panel">
  <h3>Tasks</h3>
  {#if group.jobs?.length}
    <TaskTable tasks={group.jobs} {reload} />
  {:else if group.jobs && onlyDocker}
    <p class="small muted">No scheduled job in {group.namespaces.join(", ")}.</p>
  {:else if group.jobs}
    <p class="small muted">No backup or restore-check CronJob in {group.namespaces.join(", ")}. Label one <span class="mono">clusterdeck.io/role=backup</span> to see it here.</p>
  {/if}
  {#if group.templates?.length}
    <h4>Restore</h4>
    <DataTable head={["Template", "Parameters", ""]}>
      {#each group.templates as t (t.namespace + "/" + t.name)}
        <tr>
          <td><div class="mono">{t.name}</div>{#if t.description}<div class="small muted">{t.description}</div>{/if}{#if t.error}<div class="small err">{t.error}</div>{/if}</td>
          <td>{t.params.map((p) => p.name).join(", ") || "–"}</td>
          <td>{#if t.canAct}<button class="danger" onclick={() => openRestore(t)}>Restore…</button>{/if}</td>
        </tr>
      {/each}
    </DataTable>
  {/if}
</section>

<RestoreDialog bind:open={restoreOpen} template={restoreTemplate} />
<RollbackDialog bind:open={rollbackOpen} path="/api/docker/{encodeURIComponent(rolling)}/rollback" subject={rolling} done={reload} />
