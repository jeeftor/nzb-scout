<script lang="ts">
  import { onMount } from 'svelte'
  import DirectGroups from '../components/DirectGroups.svelte'
  import { request } from '../lib/api'
  import type { components } from '../lib/schema'

  type Config = components['schemas']['ConfigView']
  type Provider = components['schemas']['ProviderInfo']
  type Inventory = components['schemas']['HeaderArchiveInventory']

  const inventoryRefreshInterval = 15_000
  const counts = new Intl.NumberFormat()
  const sizes = new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 })
  const storageLabels: Record<Inventory['state'], string> = {
    ready: 'Archive ready',
    unavailable: 'Archive unavailable',
    disabled: 'Archive disabled',
  }

  let config = $state<Config>()
  let providers = $state<Provider[]>()
  let inventory = $state<Inventory>()
  let loading = $state(true)
  let inventoryError = $state('')
  let groupsError = $state('')
  let pending: AbortController | undefined
  let refreshAfterPending = false
  let lastInventoryRefresh = 0

  const groups = $derived.by(() => {
    const value = config?.fields['engines.directsearch.groups']?.value
    return Array.isArray(value) ? value.filter((item): item is string => typeof item === 'string') : []
  })
  const provider = $derived.by(() => {
    const selected = config?.fields['engines.directsearch.provider']?.value
    return typeof selected === 'string'
      ? providers?.find(({ name }) => name.toLowerCase() === selected.trim().toLowerCase())
      : undefined
  })
  const schedule = $derived(config?.fields.header_archive_schedule?.value)
  const scheduleTime = $derived(config?.fields.header_archive_schedule_time?.value ?? '00:00')
  const scheduleTimezone = $derived(config?.fields.header_archive_schedule_timezone?.value ?? 'UTC')
  const scheduleWeekday = $derived(config?.fields.header_archive_schedule_weekday?.value ?? 'sunday')
  const autoIndex = $derived(config?.fields.header_index_auto_import?.value === true)
  const providerProblem = $derived(provider?.disabledReason ?? (provider ? '' : 'Choose a configured NNTP provider in Settings.'))
  const settingsSection = $derived(providerProblem && providers && !providers.some(({ disabledReason }) => !disabledReason)
    ? 'connections'
    : 'directsearch')
  const archiveReady = $derived(!inventoryError && inventory?.state === 'ready')
  const storageFirst = $derived(!archiveReady || !groups.length || !!groupsError)
  const archiveDatasets = $derived(inventory?.datasets
    .filter((dataset) => dataset.provider === provider?.name) ?? [])
  const archiveBytes = $derived(inventory?.datasets.reduce((total, dataset) => total + dataset.storedBytes, 0) ?? 0)

  onMount(() => {
    void refresh()
    return () => pending?.abort()
  })

  async function refresh(mode: 'full' | 'progress' | 'finished' = 'full') {
    if (mode === 'progress' && (pending || Date.now() - lastInventoryRefresh < inventoryRefreshInterval)) return
    if (mode === 'finished' && pending) {
      refreshAfterPending = true
      return
    }
    refreshAfterPending = false
    lastInventoryRefresh = Date.now()
    pending?.abort()
    const controller = new AbortController()
    pending = controller
    const { signal } = controller
    if (mode === 'full') {
      loading = true
      inventoryError = ''
      groupsError = ''
    }

    const storage = request<Inventory>('/api/v1/header-archive', { signal })
      .then((value) => {
        if (signal.aborted) return
        inventory = value
        inventoryError = ''
      })
      .catch(() => {
        if (!signal.aborted && mode === 'full') inventoryError = 'Could not refresh the archive status.'
      })
    const groupSettings = mode === 'full' ? Promise.all([
      request<Config>('/api/v1/config', { signal }),
      request<Provider[]>('/api/v1/providers', { signal }),
    ]).then(([savedConfig, savedProviders]) => {
      if (signal.aborted) return
      config = savedConfig
      providers = savedProviders
    }).catch(() => { if (!signal.aborted) groupsError = 'Could not load your Direct search groups.' }) : undefined

    await Promise.all([storage, groupSettings])
    if (!signal.aborted) {
      pending = undefined
      loading = false
      if (refreshAfterPending) void refresh('finished')
    }
  }

  function formatSize(bytes: number | undefined) {
    if (bytes === undefined) return 'Unavailable'
    const units = ['B', 'kB', 'MB', 'GB', 'TB', 'PB', 'EB']
    let unit = 0
    while (bytes >= 1000 && unit < units.length - 1) {
      bytes /= 1000
      unit += 1
    }
    return sizes.format(bytes) + ' ' + units[unit]
  }
</script>

<svelte:head><title>Headers · nzb-scout</title></svelte:head>

<h1>Headers</h1>
<p class="muted">Save Usenet headers and see how much of each group’s retention your archive covers.</p>

{#snippet archiveStorage()}
  <section aria-labelledby="archive-heading">
    <div class="section-header">
      <h2 id="archive-heading">Archive storage</h2>
      <button type="button" class="button-ghost" disabled={loading} onclick={() => { void refresh() }}>Refresh archive status</button>
    </div>
    {#if inventoryError}
      <p class="error" role="status">{inventoryError}</p>
    {:else if inventory}
      <p class="storage-status" data-state={inventory.state} role="status">{storageLabels[inventory.state]}</p>
      {#if inventory.state === 'ready'}
        <dl class="storage-metrics">
          <div><dt>Mount state</dt><dd>Mounted</dd></div>
          <div><dt>Free space</dt><dd>{formatSize(inventory.availableBytes)}</dd></div>
          <div><dt>Archive size</dt><dd>{formatSize(archiveBytes)}</dd></div>
          <div><dt>Groups with batches</dt><dd>{counts.format(inventory.datasets.length)}</dd></div>
        </dl>
      {:else if inventory.state === 'unavailable'}
        <p class="muted">Check the archive mount and marker file, then refresh.</p>
      {:else}
        <p class="muted">Set <code class="env-var">NZBSCOUT_HEADER_ARCHIVE_DIR</code> to save headers. You can still check coverage and sample headers below.</p>
      {/if}
    {:else if loading}
      <p class="muted" role="status">Loading archive status…</p>
    {/if}
  </section>
{/snippet}

<div class="headers-layout">
  {#if storageFirst}{@render archiveStorage()}{/if}
  <section aria-labelledby="header-groups-heading">
    <div class="section-header">
      <h2 id="header-groups-heading">Direct search groups</h2>
      <a href={`/settings?section=${settingsSection}`}>Open Settings</a>
    </div>
    {#if groupsError}
      <p class="error" role="status">{groupsError}</p>
    {:else if config && providers}
      {#if groups.length}
        {#if schedule === '30m'}
          <p class="muted">Scheduled catch-up runs every 30 minutes for groups with a saved batch and an available archive.</p>
        {:else if schedule === 'nightly' || schedule === 'weekly'}
          <p class="muted">Scheduled catch-up runs {schedule === 'nightly' ? 'nightly' : `every ${String(scheduleWeekday).replace(/^./, (letter) => letter.toUpperCase())}`} at {scheduleTime} ({scheduleTimezone}) for groups with a saved batch and an available archive.</p>
        {/if}
        <DirectGroups
          id="header-groups"
          {groups}
          editable={false}
          workspace
          entry=""
          {provider}
          {providerProblem}
          archiveAvailable={archiveReady}
          {archiveDatasets}
          indexAvailable={inventory?.state === 'ready' || inventory?.state === 'unavailable'}
          {autoIndex}
          onArchiveInventoryChange={(finished) => { void refresh(finished ? 'finished' : 'progress') }}
          onChange={() => {}}
        />
      {:else}
        <p class="muted">Add a newsgroup under Direct search in Settings to run header diagnostics.</p>
      {/if}
    {:else if loading}
      <p class="muted" role="status">Loading Direct search groups…</p>
    {/if}
  </section>
  {#if !storageFirst}{@render archiveStorage()}{/if}
</div>

<style>
  .headers-layout {
    display: grid;
    gap: 1rem;
    max-inline-size: 68rem;
  }

  section {
    min-inline-size: 0;
    padding: clamp(1rem, 3vw, 1.75rem);
    border: 1px solid var(--line);
    border-radius: var(--panel-radius);
    background: var(--petrol-raised);
    box-shadow: var(--shadow-panel);
  }

  .section-header {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: .75rem 1rem;
    margin-block-end: .875rem;
  }

  .section-header h2 { margin: 0; }
  .section-header a { color: var(--action); font-weight: 650; }
  section > p:last-child { margin-block-end: 0; }
  code { overflow-wrap: anywhere; }

  .storage-status { font-weight: 650; }
  .storage-status[data-state='ready'] { color: var(--verdigris); }
  .storage-status[data-state='unavailable'] { color: var(--sodium-text); }

  dl {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 8rem), 1fr));
    gap: .5rem 1rem;
    margin: 0;
  }

  dt { color: var(--lichen); font-size: var(--t-small); }
  dd { margin: .2rem 0 0; font-weight: 650; overflow-wrap: anywhere; }

  .storage-metrics {
    padding: .75rem;
    border: 1px solid var(--line);
    border-radius: .5rem;
    background: var(--surface-subtle);
  }

  .storage-metrics dd { font-size: var(--t-lead); }
</style>
