<script>
  // status is what the server says about an item: { text, tone }.
  let { status } = $props();
</script>

<span class="badge {status.tone}">{status.text}</span>
