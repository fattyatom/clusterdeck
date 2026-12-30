<script>
  import { appsHref } from "../lib/format.js";
  import { envLabel, plural } from "../lib/catalog.js";
  import Badge from "./Badge.svelte";

  // The name of something: it opens the app it belongs to, or href, and shows
  // how that app is doing under the pointer or the keyboard's focus.
  let { owner, href = owner && appsHref(owner.env, owner.group), children } = $props();
  const id = $props.id();
  let link = $state();
  let card = $state();

  // A popover lies above the page, so the scrolling box of a table cannot cut it off.
  function show() {
    card.showPopover();
    const at = link.getBoundingClientRect();
    const below = at.bottom + card.offsetHeight <= innerHeight;
    card.style.left = `${Math.max(8, Math.min(at.left, innerWidth - card.offsetWidth - 8))}px`;
    card.style.top = `${below ? at.bottom : at.top - card.offsetHeight}px`;
  }
  const hide = () => card?.hidePopover();
</script>

<svelte:window onscrollcapture={hide} onkeydown={(e) => e.key === "Escape" && hide()} />

{#if owner}
  <span class="item" role="presentation" onmouseenter={show} onmouseleave={hide} onfocusin={show} onfocusout={hide}>
    <a bind:this={link} {href} aria-describedby={id}>{@render children()}</a>
    <span bind:this={card} {id} class="item-card" role="tooltip" popover="manual">
      <span class="item-head"><b>{owner.group}</b> <span class="tag env-{owner.env}">{envLabel(owner.env)}</span> <Badge status={owner.status} /></span>
      <span class="small muted">{owner.ready}/{owner.desired} pods ready · {plural(owner.restarts, "restart")}</span>
    </span>
  </span>
{:else if href}<a {href}>{@render children()}</a>
{:else}{@render children()}{/if}
