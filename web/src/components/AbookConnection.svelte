<script lang="ts">
  import { onMount } from 'svelte'
  import { request } from '../lib/api'
  import type { components } from '../lib/schema'
  import EnvironmentText from './EnvironmentText.svelte'

  let configured = $state<boolean>()
  let statusError = $state(false)
  let testing = $state(false)
  let result = $state('')
  let failed = $state(false)
  const lifetime = new AbortController()

  onMount(() => {
    void request<components['schemas']['AbookStatus']>('/api/v1/abook/status', { signal: lifetime.signal })
      .then((status) => { configured = status.configured })
      .catch(() => { if (!lifetime.signal.aborted) statusError = true })
    return () => lifetime.abort()
  })

  async function testConnection() {
    testing = true
    failed = false
    result = ''
    try {
      await request<components['schemas']['AbookCapabilities']>('/api/v1/abook/capabilities', { signal: lifetime.signal })
      result = 'Catalogue access verified.'
    } catch (cause) {
      if (!lifetime.signal.aborted) {
        failed = true
        result = cause instanceof Error ? cause.message : 'Could not verify catalogue access.'
      }
    } finally {
      if (!lifetime.signal.aborted) testing = false
    }
  }
</script>

{#if statusError}
  <p role="status" class="muted">Could not load the catalogue connection status.</p>
{:else if configured === undefined}
  <p class="muted">Checking catalogue setup…</p>
{:else if configured}
  <p>Developer key configured.</p>
  <div class="connection-actions">
    <button type="button" class="button-ghost" disabled={testing} onclick={testConnection}>
      {testing ? 'Testing…' : 'Test abook.link connection'}
    </button>
    <a href="/abook">Search abook.link</a>
  </div>
  {#if result}<p role={failed ? 'alert' : 'status'}>{result}</p>{/if}
{:else}
  <p class="muted"><EnvironmentText text="Set NZBSCOUT_ABOOK_API_KEY or mount a secret using NZBSCOUT_ABOOK_API_KEY_FILE with a read-only abook.link developer key, then restart Scout." /></p>
{/if}

<style>
  p { margin-block: 0 .625rem; }
  p:last-child { margin-block-end: 0; }
  .connection-actions { display: flex; align-items: center; flex-wrap: wrap; gap: .625rem; }
  .connection-actions + p { margin-block-start: .625rem; }
</style>
