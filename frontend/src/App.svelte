<script>
  import { api } from "./lib/api.js";
  import { address, readAddress } from "./lib/address.svelte.js";
  import { notice, confirmation, settleConfirmation } from "./lib/notify.svelte.js";
  import ActionDialog from "./components/ActionDialog.svelte";
  import Freshness from "./components/Freshness.svelte";
  import Modal from "./components/Modal.svelte";
  import Output from "./components/Output.svelte";
  import Overview from "./views/Overview.svelte";
  import Apps from "./views/Apps.svelte";
  import AppReleases from "./views/AppReleases.svelte";
  import Activity from "./views/Activity.svelte";
  import ContainerPage from "./views/ContainerPage.svelte";
  import Containers from "./views/Containers.svelte";
  import Tasks from "./views/Tasks.svelte";
  import Infra from "./views/Infra.svelte";

  let config = $state(null);
  let error = $state("");
  const route = $derived(address.route);
  let confirmBusy = $state(false);

  api("/api/config")
    .then((c) => {
      config = c;
      document.title = `${c.clusterName} · clusterdeck`;
    })
    .catch((e) => (error = e.message));

  const tabs = $derived([
    ["overview", "Overview"],
    ["apps", "Apps"],
    ["containers", "Containers"],
    ["activity", "Activity"],
    ["tasks", "Tasks"],
    ["infra", "Infra"],
  ]);
  const activeTab = $derived(["app", "releases"].includes(route.view) ? "apps" : route.view === "container" ? "containers" : route.view);
</script>

<svelte:window
  onhashchange={() => {
    notice.open = false;
    if (!confirmBusy) confirmation.open = false;
    readAddress();
  }}
/>

<header class="top">
  <div class="brand"><span class="logo" aria-hidden="true"></span><span>{config?.clusterName ?? "clusterdeck"}</span></div>
  <nav aria-label="Sections">
    {#each tabs as [id, label]}
      <a href="#{id}" class:active={activeTab === id} aria-current={activeTab === id ? "page" : undefined}>{label}</a>
    {/each}
  </nav>
  <Freshness />
  {#if config}<div class="who">{config.user}{config.actionsEnabled ? "" : " · read-only"}{#if config.logout} · <a href={config.logout}>Sign out</a>{/if}</div>{/if}
</header>

<main class:wide={activeTab === "apps"}>
  {#if error}
    <p class="err">{error}</p>
  {:else if config}
    {#if route.view === "overview"}<Overview />
    {:else if route.view === "apps"}<Apps {config} env={route.env} group={route.group} />
    {:else if route.view === "app" || route.view === "releases"}{#key JSON.stringify(route)}<AppReleases {config} target={route} />{/key}
    {:else if route.view === "containers"}<Containers {config} />
    {:else if route.view === "container"}{#key JSON.stringify(route)}<ContainerPage {config} namespace={route.namespace} name={route.name} />{/key}
    {:else if route.view === "activity"}<Activity {config} />
    {:else if route.view === "tasks"}<Tasks />
    {:else if route.view === "infra"}<Infra {config} />
    {/if}
  {/if}
</main>

<Modal bind:open={notice.open} title={notice.title} tone={notice.tone}>
  <Output text={notice.text} />
  {#snippet footer()}<button class="primary" onclick={() => (notice.open = false)}>Close</button>{/snippet}
</Modal>

<ActionDialog
  bind:open={confirmation.open}
  title={confirmation.title}
  size="sm"
  label={confirmation.label}
  done={confirmation.done || confirmation.title}
  run={() => { confirmBusy = true; return confirmation.run(); }}
  onsettled={(ok) => { confirmBusy = false; settleConfirmation(ok); }}
  oncancel={() => settleConfirmation(null)}
>
  <p class="confirm-text">{confirmation.text}</p>
</ActionDialog>
