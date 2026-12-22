<script>
  import { api } from "./lib/api.js";
  import { parseRoute } from "./lib/format.js";
  import { notice, confirmation, settleConfirmation } from "./lib/notify.svelte.js";
  import ActionDialog from "./components/ActionDialog.svelte";
  import Modal from "./components/Modal.svelte";
  import Output from "./components/Output.svelte";
  import Overview from "./views/Overview.svelte";
  import Apps from "./views/Apps.svelte";
  import AppReleases from "./views/AppReleases.svelte";
  import Activity from "./views/Activity.svelte";
  import Backups from "./views/Backups.svelte";
  import Docker from "./views/Docker.svelte";
  import Load from "./views/Load.svelte";
  import InFlight from "./views/InFlight.svelte";

  let config = $state(null);
  let error = $state("");
  let route = $state(parseRoute(location.hash));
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
    ["activity", "Activity"],
    ["inflight", "In flight"],
    ...(config?.docker ? [["docker", "Docker"]] : []),
    ["backups", "Backups"],
    ["load", "Load"],
  ]);
  const activeTab = $derived(["app", "releases"].includes(route.view) ? "apps" : route.view);
</script>

<svelte:window
  onhashchange={() => {
    notice.open = false;
    if (!confirmBusy) confirmation.open = false;
    route = parseRoute(location.hash);
  }}
/>

<header class="top">
  <div class="brand"><span class="logo" aria-hidden="true"></span><span>{config?.clusterName ?? "clusterdeck"}</span></div>
  <nav aria-label="Sections">
    {#each tabs as [id, label]}
      <a href="#{id}" class:active={activeTab === id} aria-current={activeTab === id ? "page" : undefined}>{label}</a>
    {/each}
  </nav>
  {#if config}<div class="who">{config.user}{config.actionsEnabled ? "" : " · read-only"}{#if config.logout} · <a href={config.logout}>Sign out</a>{/if}</div>{/if}
</header>

<main class:wide={activeTab === "apps"}>
  {#if error}
    <p class="err">{error}</p>
  {:else if config}
    {#if route.view === "overview"}<Overview />
    {:else if route.view === "apps"}<Apps {config} env={route.env} group={route.group} />
    {:else if route.view === "app" || route.view === "releases"}{#key JSON.stringify(route)}<AppReleases {config} target={route} />{/key}
    {:else if route.view === "activity"}<Activity {config} />
    {:else if route.view === "docker"}<Docker {config} />
    {:else if route.view === "backups"}<Backups {config} />
    {:else if route.view === "load"}<Load {config} />
    {:else if route.view === "inflight"}<InFlight />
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
