<script>
  import { post } from "../lib/api.js";
  import { fmtAge, fmtBytes, fmtCores } from "../lib/format.js";
  import { confirmAction } from "../lib/notify.svelte.js";
  import { severity } from "../lib/sort.js";
  import DataTable from "./DataTable.svelte";
  import ItemLink from "./ItemLink.svelte";
  import LogViewer from "./LogViewer.svelte";

  // everywhere is a list of more than one app, which has to say where each runs.
  let { containers, reload, everywhere = false } = $props();
  const name = (c) => (everywhere ? `${c.namespace}/${c.name}` : c.name);
  const head = $derived([
    { title: "Container", by: name },
    ...(everywhere ? [{ title: "Platform", by: (c) => c.platform }] : []),
    { title: "State", by: (c) => severity(c.status) },
    { title: "CPU", by: (c) => c.cpuUsageMilli },
    { title: "Memory", by: (c) => c.memUsageBytes },
    { title: "Restarts", by: (c) => c.restarts },
    { title: "Age", by: (c) => c.started && Date.now() - Date.parse(c.started) },
    { title: "Node", by: (c) => c.node },
    "",
  ]);

  let open = $state(false);
  let target = $state({ namespace: "", name: "", containers: [] });
  let container = $state("");
  function logs(c, inner) {
    target = c;
    container = inner;
    open = true;
  }

  async function restart(c) {
    const ran = await confirmAction({
      title: "Restart pod",
      text: `Delete pod ${c.namespace}/${c.name}? Its controller starts a replacement.`,
      label: "Restart pod",
      run: () => post(`/api/pods/${c.namespace}/${c.name}/restart`),
    });
    if (ran !== null) reload();
  }
</script>

<DataTable name="containers" {head} rows={containers}>
  {#snippet children(rows)}{#each rows as c (`${c.platform} ${c.namespace}/${c.name}`)}
    <tr>
      <td class="mono pod-name" title={name(c)}><ItemLink owner={c.owner}>{name(c)}</ItemLink>{#if everywhere}<div class="small muted clamp2">{c.images.join(", ")}</div>{/if}</td>
      {#if everywhere}<td>{c.platform}</td>{/if}
      <td><span class="state {c.status.tone}"><span class="dot" aria-hidden="true"></span>{c.status.text}</span></td>
      <td class="nowrap">{fmtCores(c.cpuUsageMilli)}</td>
      <td class="nowrap">{fmtBytes(c.memUsageBytes)}</td>
      <td class={c.restarts ? "warn" : "muted"}>{c.restarts ?? "–"}</td>
      <td class="nowrap">{fmtAge(c.started)}</td>
      <td class="mono small">{c.node || "–"}</td>
      <td>
        <span class="actions nowrap">
          {#each c.containers as inner}
            <button onclick={() => logs(c, inner)}>{c.containers.length > 1 ? `Logs: ${inner}` : "Logs"}</button>
          {/each}
          {#if c.canAct}<button onclick={() => restart(c)}>Restart</button>{/if}
        </span>
      </td>
    </tr>
  {/each}{/snippet}
</DataTable>

<LogViewer bind:open namespace={target.namespace} pod={target.name} containers={target.containers} bind:container />
