<script lang="ts">
  import { engineName } from '../lib/engine-name'

  let { engines, label }: { engines: string[]; label: string } = $props()
</script>

<ul role="list" aria-label={label}>
  {#each engines as engine (engine)}
    <li class="outcome-badge" data-engine={engine}>{engineName(engine)}</li>
  {/each}
</ul>

<style>
  ul {
    display: flex;
    flex-wrap: wrap;
    justify-content: var(--engine-badges-align, flex-start);
    gap: .25rem;
    list-style: none;
    margin: 0;
    padding: 0;
  }
</style>
