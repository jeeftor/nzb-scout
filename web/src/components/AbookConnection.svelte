<script lang="ts">
  import { onMount } from 'svelte'
  import { request } from '../lib/api'
  import type { components } from '../lib/schema'
  import EnvironmentText from './EnvironmentText.svelte'

  const { setupEnabled }: { setupEnabled: boolean } = $props()

  let configured = $state<boolean>()
  let statusError = $state(false)
  let testing = $state(false)
  let result = $state('')
  let scopes = $state<string[]>([])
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
    scopes = []
    try {
      const capabilities = await request<components['schemas']['AbookCapabilities']>('/api/v1/abook/capabilities', { signal: lifetime.signal })
      scopes = capabilities.scopes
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

<section aria-labelledby="abook-developer-key">
  <h3 id="abook-developer-key">Developer key</h3>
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
      {#if setupEnabled}<a href="#setup-heading">Manage API key in connection setup</a>{/if}
    </div>
    {#if result}
      <p role={failed ? 'alert' : 'status'}>{result}</p>
      {#if scopes.length}
        <p class="muted scopes">Key scopes {#each scopes as scope}<code>{scope}</code>{/each}</p>
      {/if}
    {/if}
  {:else}
    <p>On abook.link, open <strong>Security → API keys</strong>. Name your key, select <strong>Read-only</strong>, choose an expiry date, then select <strong>Create key</strong>. Copy your key when it appears. Your account needs catalogue access.</p>
    <p><a href="https://abook.link/d/112498-making-an-api-key" target="_blank" rel="noopener noreferrer">How to make an abook.link API key</a></p>
    {#if setupEnabled}
      <p class="muted">Unlock <a href="#setup-heading">connection setup</a> and open abook.link catalogue to set your API key.</p>
    {:else}
      <p class="muted"><EnvironmentText text="Set NZBSCOUT_ABOOK_API_KEY or mount a secret using NZBSCOUT_ABOOK_API_KEY_FILE with a read-only abook.link developer key, then restart Scout." /></p>
    {/if}
  {/if}
</section>

<section aria-labelledby="abook-forum-account">
  <h3 id="abook-forum-account">Forum account</h3>
  {#if setupEnabled}
    <p><a href="#setup-heading">Open connection setup</a> and unlock it to load boards from your forum account.</p>
  {:else}
    <p class="muted">Enable <a href="#setup-heading">connection setup</a> to load boards from your forum account.</p>
  {/if}
  <p class="muted">Sign in on abook.link in this browser to open discussions.</p>
</section>

<style>
  h3 { margin-block: 0 .5rem; }
  section + section { margin-block-start: 1rem; padding-block-start: 1rem; border-block-start: 1px solid var(--line); }
  .scopes { display: flex; flex-wrap: wrap; gap: .5rem; }
  p { margin-block: 0 .625rem; }
  p:last-child { margin-block-end: 0; }
  .connection-actions { display: flex; align-items: center; flex-wrap: wrap; gap: .625rem; }
  .connection-actions + p { margin-block-start: .625rem; }
</style>
