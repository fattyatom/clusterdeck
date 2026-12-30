<script>
  import { api } from "../lib/api.js";
  import { address, filterBy } from "../lib/address.svelte.js";
  import { appsHref, containerHref } from "../lib/format.js";
  import { envLabel } from "../lib/catalog.js";
  import { poll } from "../lib/poll.svelte.js";
  import ContainerTable from "../components/ContainerTable.svelte";
  import FoundLogs from "../components/FoundLogs.svelte";
  import LogViewer from "../components/LogViewer.svelte";
  import Usage from "../components/Usage.svelte";
  import Warnings from "../components/Warnings.svelte";

  let { config, namespace, name } = $props();
  const page = poll(() => api("/api/containers"));
  const container = $derived(page.data?.containers.find((c) => c.namespace === namespace && c.name === name));
  const apiPath = $derived(`/api/containers/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}`);
  // Only a pod that is still there can be asked itself what it writes.
  const canFollow = $derived(!!container?.containers.length);
  const fromPod = $derived(canFollow && (!config.appLogs || address.query.logs === "pod"));
</script>

{#snippet switcher()}
  {#if canFollow && config.appLogs}
    <span class="segmented" role="group" aria-label="Which logs">
      <button class:on={!fromPod} aria-pressed={!fromPod} onclick={() => filterBy({ logs: "" })}>History</button>
      <button class:on={fromPod} aria-pressed={fromPod} onclick={() => filterBy({ logs: "pod" })}>From the pod</button>
    </span>
  {/if}
{/snippet}

<header class="app-head">
  <h2>{name}</h2>
  <div class="small muted">
    <a href="#containers">Containers</a> · <span class="mono">{namespace}</span>
    {#if container?.owner} · <a href={appsHref(container.owner.env, container.owner.group)}>{container.owner.group} ({envLabel(container.owner.env)}) →</a>{/if}
  </div>
</header>
{#if page.error}<p class="err">{page.error}</p>{/if}
{#if !page.data}
  {#if !page.error}<p class="muted">Loading…</p>{/if}
{:else}
  {#if container}<div class="panel-gap"><ContainerTable containers={[container]} reload={page.reload} everywhere /></div>
  {:else}<div class="callout warn small">This container is gone. What is known of it is below.</div>{/if}
  {#if container?.platform !== "Docker"}<Warnings path={apiPath} />{/if}
  {#if config.usage}<Usage path={apiPath} />{/if}
  {#if fromPod}<LogViewer {namespace} pod={name} containers={container.containers} {switcher} />
  {:else if config.appLogs}<FoundLogs path={apiPath} here={containerHref(namespace, name)} {switcher} />{/if}
{/if}
