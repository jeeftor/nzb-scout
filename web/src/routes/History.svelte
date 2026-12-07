<script lang="ts">
  import { onMount } from 'svelte'
  import { request } from '../lib/api'
  import type { components } from '../lib/schema'

  type SendState = components['schemas']['SABJobState']
  type Send = components['schemas']['SendRecord']
  type Download = components['schemas']['SABStatus']
  type Page = components['schemas']['HistoryPage']
  type HistoryItem = Page['items'][number]

  const labels: Record<string, string> = {
    easynews: 'Easynews', nzbindex: 'NZBIndex', binsearch: 'BinSearch', nzbking: 'NZBKing', directsearch: 'Direct search',
  }
  const statusLabels: Record<SendState, string> = {
    queued: 'Queued', downloading: 'Downloading', paused: 'Paused', completed: 'Completed', failed: 'Failed', unknown: 'Unknown',
  }
  const dateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })
  let filter = $state('')
  let appliedFilter = $state('')
  let items = $state<HistoryItem[]>([])
  let next = $state('')
  let loading = $state(true)
  let failure = $state('')
  let retryCursor = $state('')
  let statuses = $state<Record<string, Download>>({})
  let filterTimer: ReturnType<typeof setTimeout> | undefined
  let pageRequest: AbortController | undefined
  let statusRequest: AbortController | undefined

  onMount(() => {
    void loadPage()
    const interval = setInterval(() => { void pollStatuses() }, 3000)
    return () => {
      clearTimeout(filterTimer)
      clearInterval(interval)
      pageRequest?.abort()
      statusRequest?.abort()
    }
  })

  async function loadPage(cursor = '') {
    pageRequest?.abort()
    const pending = new AbortController()
    pageRequest = pending
    if (!cursor) {
      appliedFilter = filter.trim()
      items = []
      next = ''
      statusRequest?.abort()
      statusRequest = undefined
      statuses = {}
    }
    loading = true
    failure = ''
    const query = new URLSearchParams({ limit: '25' })
    if (appliedFilter) query.set('q', appliedFilter)
    if (cursor) query.set('cursor', cursor)
    try {
      const page = await request<Page>(`/api/v1/history?${query}`, { signal: pending.signal })
      if (pending.signal.aborted) return
      items = [...items, ...page.items]
      next = page.nextCursor ?? ''
      void pollStatuses()
    } catch (error) {
      if (pending.signal.aborted) return
      failure = error instanceof Error ? error.message : 'Could not load search history.'
      retryCursor = cursor
    } finally {
      if (!pending.signal.aborted) loading = false
    }
  }

  function filterSoon() {
    clearTimeout(filterTimer)
    filterTimer = setTimeout(() => { void loadPage() }, 250)
  }

  function filterNow(event: SubmitEvent) {
    event.preventDefault()
    clearTimeout(filterTimer)
    void loadPage()
  }

  async function pollStatuses() {
    if (statusRequest) return
    const ids = new Set<string>()
    for (const { sends } of items) {
      for (const send of sends) {
        const status = statuses[send.nzoId]?.status ?? send.status
        if (status !== 'completed' && status !== 'failed') ids.add(send.nzoId)
      }
    }
    if (!ids.size) return
    const pending = new AbortController()
    statusRequest = pending
    const updates = await Promise.allSettled(Array.from(ids, async (id) => {
      const data = await request<Download>(`/api/v1/sab/status/${encodeURIComponent(id)}`, { signal: pending.signal })
      return [id, data] as const
    }))
    if (pending.signal.aborted) return
    for (const update of updates) {
      if (update.status === 'fulfilled') statuses[update.value[0]] = update.value[1]
    }
    statusRequest = undefined
  }

  function dateLabel(value: string) {
    const date = new Date(value)
    return Number.isNaN(date.getTime()) ? value : dateFormat.format(date)
  }

  function outcome(job: HistoryItem['job']) {
    if (job.status === 'running') return 'Searching'
    if (job.status === 'cancelled') return 'Cancelled'
    if (job.status === 'failed') return 'Failed'
    if (job.hit) return `Found by ${labels[job.hit.engine] ?? job.hit.engine}`
    return 'Nothing found'
  }

  function repeatSearch(query: HistoryItem['job']['query']) {
    const values = new URLSearchParams({ header: query.header, title: query.title, auto: '1' })
    if (query.date) values.set('date', query.date)
    if (query.engines?.length) values.set('engines', query.engines.join(','))
    if (query.firstHit !== undefined) values.set('first_hit', String(query.firstHit))
    for (const group of query.groups ?? []) values.append('group', group)
    return `/search?${values}`
  }

  function sendStatus(send: Send) {
    const data = statuses[send.nzoId]
    const status = data?.status ?? send.status
    const percent = data?.percent
    if (status === 'downloading' && typeof percent === 'number' && Number.isFinite(percent)) {
      return `${statusLabels[status]} ${Math.min(100, Math.max(0, Math.round(percent)))}%`
    }
    return statusLabels[status] ?? 'Unknown'
  }
</script>

<svelte:head><title>History · nzb-scout</title></svelte:head>

<div class="page-heading"><h1>History</h1></div>
<form class="history-filter" onsubmit={filterNow}>
  <label for="history-filter">Filter by header or title</label>
  <div class="filter-inputs">
    <input id="history-filter" type="search" bind:value={filter} oninput={filterSoon} />
    <button type="submit" class="button-ghost">Filter</button>
  </div>
</form>

{#if failure}
  <div class="history-error" role="alert">
    <p>{failure}</p>
    <button type="button" class="button-ghost" onclick={() => loadPage(retryCursor)}>Try again</button>
  </div>
{/if}

{#if items.length}
  <table class="history-table">
    <thead><tr><th scope="col">Header</th><th scope="col">Title</th><th scope="col">When</th><th scope="col">Outcome</th><th scope="col">Sends</th><th scope="col">Actions</th></tr></thead>
    <tbody>
      {#each items as { job, sends } (job.id)}
        <tr>
          <td class="history-header mono">{job.query.header}</td>
          <td class="history-title">{job.query.title}</td>
          <td class="history-date"><time datetime={job.createdAt}>{dateLabel(job.createdAt)}</time></td>
          <td class="history-outcome">{outcome(job)}</td>
          <td class="history-sends">
            {#if sends.length}
              <ul>
                {#each sends as send (send.id)}
                  <li><span>{send.name}</span> <span class="status-pill" data-status={statuses[send.nzoId]?.status ?? send.status}>{sendStatus(send)}</span></li>
                {/each}
              </ul>
            {:else}<span class="muted">No sends</span>{/if}
          </td>
          <td class="history-actions">
            <a class="button-ghost" href={`/jobs/${encodeURIComponent(job.id)}`}>Open</a>
            <a class="button-ghost" href={repeatSearch(job.query)}>Search again</a>
          </td>
        </tr>
      {/each}
    </tbody>
  </table>
{:else if !loading && !failure}
  <p class="empty-state" role="status">{appliedFilter ? 'No searches match this filter.' : 'No searches yet. Searches you run show up here.'}</p>
{/if}

{#if loading}
  <p class="muted" role="status">Loading history…</p>
{:else if next && !failure}
  <button type="button" class="button-ghost load-more" onclick={() => loadPage(next)}>Load more</button>
{/if}

<style>
  .history-filter { display: grid; gap: 4px; max-width: 28rem; margin-block: 16px 24px; }
  .filter-inputs { display: flex; gap: 8px; }
  .filter-inputs input { flex: 1; min-width: 0; }
  .history-error { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
  .history-table { width: 100%; }
  .history-header, .history-title { overflow-wrap: anywhere; }
  .history-date, .history-outcome { color: var(--lichen); }
  .history-sends ul { list-style: none; padding: 0; margin: 0; }
  .history-sends li + li { margin-top: 4px; }
  .history-actions a { white-space: nowrap; margin: 2px; }
  .load-more { margin-top: 16px; }
  @media (max-width: 767px) {
    .history-table, .history-table tbody { display: block; }
    .history-table thead { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
    .history-table tr { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 4px 12px; padding-block: 12px; border-bottom: 1px solid var(--line); }
    .history-table td { display: block; padding: 0; border: 0; min-width: 0; }
    .history-header { grid-column: 1 / -1; }
    .history-title { grid-column: 1 / -1; }
    .history-sends, .history-actions { grid-column: 1 / -1; }
    .history-actions { display: flex; flex-wrap: wrap; gap: 8px; }
    .history-actions a { margin: 0; }
  }
</style>
