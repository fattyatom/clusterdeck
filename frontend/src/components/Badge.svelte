<script>
  import { tone } from "../lib/format.js";
  // The server sends status as { text, tone }. A plain state is one it does not judge yet.
  let { status, label } = $props();
  const s = $derived(status?.tone ? status : { text: status, tone: tone(status) });
</script>

<span class="badge {s.tone}">{label ?? s.text ?? "–"}</span>
