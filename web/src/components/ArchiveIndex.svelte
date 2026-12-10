<script lang="ts">
  import { untrack } from 'svelte'
  import { request } from '../lib/api'
  import type { components } from '../lib/schema'

  type IndexStatus = components['schemas']['GroupIndexStatus']
  type IndexMatches = components['schemas']['GroupIndexMatches']

  type Session = {
    url: string
    signal: AbortSignal
    poll?: ReturnType<typeof setTimeout>
  }

  let { provider, group, automatic = false, onStatusChange }: {
    provider: string
    group: string
    automatic?: boolean
    onStatusChange?: (status: IndexStatus | undefined) => void
  } = $props()

  const number = new Intl.NumberFormat()
  const decimal = new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 })
  const date = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeZone: 'UTC' })
  const indexPath = $derived('/api/v1/providers/' + encodeURIComponent(provider) + '/groups/index')
  let session: Session | undefined = $state.raw()
  let status = $state<IndexStatus>()
  let statusError = $state('')
  let importing = $state(false)
  let query = $state('')
  let searchedQuery = $state('')
  let searching = $state(false)
  let searchError = $state('')
  let results = $state<IndexMatches>()
  let reading = $state(false)
  let loading = $state(true)

  $effect(() => {
    const controller = new AbortController()
    const current: Session = { url: indexPath + '?' + new URLSearchParams({ group }), signal: controller.signal }
    session = current
    status = undefined
    statusError = ''
    importing = false
    query = ''
    searchedQuery = ''
    searching = false
    searchError = ''
    results = undefined
    loading = true
    reading = false
    untrack(() => {
      onStatusChange?.(undefined)
      void readStatus(current)
    })

    const updateVisibility = () => {
      clearTimeout(current.poll)
      if (!document.hidden) void readStatus(current)
    }
    document.addEventListener('visibilitychange', updateVisibility)
    return () => {
      controller.abort()
      clearTimeout(current.poll)
      document.removeEventListener('visibilitychange', updateVisibility)
    }
  })

  function schedulePoll(current: Session) {
    clearTimeout(current.poll)
    const running = status?.state === 'running'
    if (!current.signal.aborted && !document.hidden && (running || automatic)) {
      current.poll = setTimeout(() => { void readStatus(current) }, running ? 1000 : 5000)
    }
  }

  function applyStatus(result: IndexStatus) {
    status = result
    if (result.state !== 'running' || (result.operation !== 'rebuild' && result.formatVersion)) {
      onStatusChange?.(result)
    }
  }

  async function readStatus(current: Session) {
    if (current.signal.aborted || reading || importing) return
    reading = true
    try {
      const result = await request<IndexStatus>(current.url, { signal: current.signal })
      if (current.signal.aborted) return
      applyStatus(result)
      statusError = ''
    } catch (cause) {
      if (!current.signal.aborted) {
        statusError = cause instanceof Error ? cause.message : 'Could not read the index status.'
        onStatusChange?.(undefined)
      }
    } finally {
      if (!current.signal.aborted) {
        reading = false
        loading = false
        schedulePoll(current)
      }
    }
  }

  async function startImport(rebuild = false) {
    const current = session
    if (!current || reading || importing || status?.state === 'running') return
    importing = true
    statusError = ''
    try {
      const url = new URL(current.url, window.location.origin)
      if (rebuild) url.pathname += '/rebuild'
      const result = await request<IndexStatus>(url.pathname + url.search, { method: 'POST', signal: current.signal })
      if (!current.signal.aborted) applyStatus(result)
    } catch (cause) {
      if (!current.signal.aborted) {
        statusError = cause instanceof Error ? cause.message : 'Could not start importing the saved headers.'
      }
    } finally {
      if (!current.signal.aborted) {
        importing = false
        schedulePoll(current)
      }
    }
  }

  async function searchIndex(event: SubmitEvent) {
    event.preventDefault()
    const current = session
    const needle = query.trim()
    if (!current || !needle || searching) return
    const url = new URL(current.url, window.location.origin)
    url.pathname += '/search'
    url.searchParams.set('q', needle)
    searching = true
    searchedQuery = needle
    searchError = ''
    results = undefined
    try {
      const result = await request<IndexMatches>(url.pathname + url.search, { signal: current.signal })
      if (!current.signal.aborted) results = result
    } catch (cause) {
      if (!current.signal.aborted) {
        searchError = cause instanceof Error ? cause.message : 'Could not search the saved subjects.'
      }
    } finally {
      if (!current.signal.aborted) searching = false
    }
  }

  function size(bytes: number) {
    const units = ['B', 'kB', 'MB', 'GB', 'TB']
    let unit = 0
    while (bytes >= 1000 && unit < units.length - 1) {
      bytes /= 1000
      unit++
    }
    return decimal.format(bytes) + ' ' + units[unit]
  }

  function duration(ms: number) {
    return ms < 1000 ? number.format(ms) + ' ms' : decimal.format(ms / 1000) + ' s'
  }
</script>

<section class="archive-index" aria-label="SQLite header index">
  <div class="index-heading">
    <strong>SQLite header index</strong>
    <button type="button" class="button-ghost"
      disabled={loading || reading || importing || status?.state === 'running'}
      onclick={() => { void startImport() }}>
      {status?.state === 'running' && status.operation !== 'rebuild' ? 'Importing saved headers…' : 'Import saved headers'}
    </button>
  </div>
  <p class="muted index-note">
    {#if automatic}Completed batches are imported automatically. Use the button to import immediately or retry.
    {:else}Import archived batches into the local index to preview matching article subjects without a date.{/if}
  </p>
  {#if status?.formatVersion === 1 && !(status.operation === 'rebuild' && status.state === 'running')}
    <div class="index-heading">
      <p class="muted index-note" id={indexPath + '-rebuild-note-' + group}>Build a smaller index from all saved batches. This needs space for a second local index. Your original index remains available during the rebuild and stays on disk afterward.</p>
      <button type="button" class="button-ghost" disabled={loading || reading || importing || status.state === 'running'}
        aria-describedby={indexPath + '-rebuild-note-' + group}
        onclick={() => { void startImport(true) }}>Rebuild compact index</button>
    </div>
  {/if}
  {#if status?.automaticPaused}
    <p class="index-note error" role="status">Automatic import is paused. Fix the problem, then select Import saved headers to resume it.</p>
  {/if}

  {#if statusError || status?.state === 'failed'}
    <p class="index-note error" role="alert">{statusError || status?.error || 'The index job failed.'}</p>
  {:else if loading || status?.state === 'running' || status?.state === 'complete'}
    <p class="muted index-note" role="status">
      {#if loading}Loading index status…
      {:else if status?.state === 'running'}
        {#if status.operation === 'rebuild'}
          Rebuilding compact index · {duration(status.elapsedMs)}
          {#if status.rebuildTotalBatches} · {number.format(status.rebuildBatches ?? 0)} of {number.format(status.rebuildTotalBatches)} batches verified{/if}
        {:else}
          Import in progress · {duration(status.elapsedMs)}
        {/if}
      {:else if status?.state === 'complete'}
        {status.operation === 'rebuild' ? 'Compact index ready' : 'Import complete'} · {duration(status.elapsedMs)}
      {/if}
    </p>
  {/if}

  {#if status && !(status.operation === 'rebuild' && status.state === 'running')}
    <dl class="index-stats">
      {#if status.formatVersion}<div><dt>Index format</dt><dd>{status.formatVersion === 2 ? 'Compact' : 'Original'}</dd></div>{/if}
      <div><dt>Write-ahead log size (all groups)</dt><dd>{size(status.walBytes)}</dd></div>
    </dl>
  {/if}

  <form class="index-search" aria-label="Search SQLite header index" onsubmit={searchIndex}>
    <label>Search saved subjects <input type="search" bind:value={query} required /></label>
    <button type="submit" class="button-ghost" disabled={!query.trim() || searching}>
      {searching ? 'Searching…' : 'Search index'}
    </button>
  </form>

  {#if searchError}<p class="index-note error" role="alert">{searchError}</p>{/if}
  {#if results}
    <p class="muted index-note" role="status">
      {#if results.matches.length}
        Showing {number.format(results.matches.length)} matching article {results.matches.length === 1 ? 'row' : 'rows'} for <strong>{searchedQuery}</strong>
        · {duration(results.durationMs)}{results.hasMore ? ' · More matches available. Narrow your search to see different rows.' : ''}
      {:else}
        No matching articles for <strong>{searchedQuery}</strong> · {duration(results.durationMs)}
      {/if}
    </p>
    {#if results.matches.length}
      <ul class="index-results" aria-label="Matching articles">
        {#each results.matches as article (article.number)}
          <li>
            <strong>{article.subject}</strong>
            <span class="muted"><time datetime={article.postedAt}>{date.format(new Date(article.postedAt))}</time>
              {#if article.poster} · {article.poster}{/if} · Article {article.number}</span>
          </li>
        {/each}
      </ul>
    {/if}
  {/if}
</section>

<style>
  .archive-index {
    display: grid;
    gap: .5rem;
    min-inline-size: 0;
    padding-block-start: .75rem;
    margin-block-start: .75rem;
    border-block-start: 1px solid var(--line);
  }

  .index-heading, .index-search {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: .5rem 1rem;
  }

  .index-heading { justify-content: space-between; }
  .index-search { align-items: flex-end; }
  .index-search label { display: grid; flex: 1 1 14rem; gap: .25rem; min-inline-size: 0; }
  .index-search input { inline-size: 100%; min-inline-size: 0; }
  .index-note { margin: 0; font-size: var(--t-small); overflow-wrap: anywhere; }

  .index-stats {
    display: flex;
    flex-wrap: wrap;
    gap: .25rem 1rem;
    margin: 0;
    font-size: var(--t-small);
  }

  .index-stats dt { color: var(--lichen); }
  .index-stats dd { margin: 0; font-weight: 650; }

  .index-results { list-style: none; display: grid; gap: .5rem; margin: 0; padding: 0; }
  .index-results li {
    display: grid;
    gap: .2rem;
    background: var(--surface-subtle);
    border: 1px solid var(--line);
    border-radius: .5rem;
    padding: .5rem;
    min-inline-size: 0;
    overflow-wrap: anywhere;
  }
  .index-results li span { font-size: var(--t-small); }
</style>
