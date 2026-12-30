<script>
  import { fmtAgo } from "../lib/format.js";
  import DismissTable from "./DismissTable.svelte";
  import ItemLink from "./ItemLink.svelte";

  // Warning events of Kubernetes. One that is dismissed on any page is on all.
  let { warnings } = $props();
  const head = [
    { title: "When", by: (e) => e.time },
    { title: "Object", by: (e) => `${e.namespace}/${e.object}` },
    { title: "Reason", by: (e) => e.reason },
    "Message",
  ];
</script>

<p class="small muted">From Kubernetes, which keeps them for an hour unless it is set otherwise.</p>
<DismissTable name="warnings" {head} rows={warnings} keyOf={(e) => `${e.namespace}/${e.object} ${e.reason}`} timeOf={(e) => e.time} empty="No warning events.">
  {#snippet cells(e)}
    <td>{fmtAgo(e.time)}</td><td class="mono"><ItemLink owner={e.owner}>{e.namespace}/{e.object}</ItemLink></td><td>{e.reason}</td><td>{e.message}</td>
  {/snippet}
</DismissTable>
