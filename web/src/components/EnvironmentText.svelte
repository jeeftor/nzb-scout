<script lang="ts">
  let { text }: { text: string } = $props()
  const parts = $derived(text.split(/\b(NZBSCOUT_[A-Z0-9_]+)\b/))
</script>

{#each parts as part, index}{#if index % 2}<code class="env-var">{part}</code>{:else}{part}{/if}{/each}
