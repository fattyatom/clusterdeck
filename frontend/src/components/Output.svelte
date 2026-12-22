<script>
  import { linkify } from "../lib/format.js";

  let { text } = $props();
</script>

<pre class="output">{#each linkify(text) as part}{#if part.href}<a href={part.href} target="_blank" rel="noopener noreferrer">{part.text}</a>{:else}{part.text}{/if}{/each}</pre>
