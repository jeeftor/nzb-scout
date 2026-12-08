<script lang="ts">
  import EnvironmentText from '../components/EnvironmentText.svelte'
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
  const outcomeLabels = {
    running: 'Searching', cancelled: 'Cancelled', failed: 'Failed', done: 'Nothing found',
  }
  const statusLabels: Record<SendState, string> = {
    queued: 'Queued', downloading: 'Downloading', paused: 'Paused', completed: 'Completed', failed: 'Failed', unknown: 'Unknown',
  }
  const dayFormat = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' })
  const timeFormat = new Intl.DateTimeFormat(undefined, { timeStyle: 'short' })
  let filter = $state('')
  let appliedFilter = $state('')
  let items = $state<HistoryItem[]>([])
  let next = $state('')
  let loading = $state(true)
  let failure = $state('')
  let retryCursor = $state('')
  let statuses = $state<Record<string, Download>>({})
  let clearDialog: HTMLDialogElement
  let clearing = $state(false)
  let clearError = $state('')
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

  function openClearDialog() {
    clearError = ''
    clearDialog.showModal()
  }

  async function clearHistory(event: SubmitEvent) {
    event.preventDefault()
    if (clearing) return
    clearing = true
    clearError = ''
    try {
      await request<void>('/api/v1/history', { method: 'DELETE' })
      clearDialog.close()
      clearTimeout(filterTimer)
      filter = ''
      void loadPage()
    } catch (error) {
      clearError = error instanceof Error ? error.message : 'Could not clear search history.'
    } finally {
      clearing = false
    }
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

  function dateParts(value: string) {
    const date = new Date(value)
    return Number.isNaN(date.getTime())
      ? { day: value, time: '' }
      : { day: dayFormat.format(date), time: timeFormat.format(date) }
  }

  function contributingEngines(job: HistoryItem['job']) {
    const found = new Set((job.results ?? []).flatMap(({ engines }) => engines ?? []))
    for (const [engine, state] of Object.entries(job.engines ?? {})) {
      if (state.status === 'found' && state.count > 0) found.add(engine)
    }
    if (!found.size && job.hit?.engine) found.add(job.hit.engine)
    return [...found].sort()
  }

  function repeatSearch(query: HistoryItem['job']['query']) {
    const values = new URLSearchParams({ header: query.header, title: query.title, auto: '1' })
    if (query.date) values.set('date', query.date)
    if (query.limitGroups) values.set('limit_groups', '1')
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

<header class="history-heading">
  <h1>History</h1>
  <div class="history-toolbar">
    <form class="history-filter" onsubmit={filterNow}>
      <label for="history-filter">Filter by header or title</label>
      <div class="filter-inputs">
        <input id="history-filter" type="search" bind:value={filter} oninput={filterSoon} />
        <button type="submit" class="button-ghost">Filter</button>
      </div>
    </form>
    <button type="button" class="button-ghost clear-history-trigger" onclick={openClearDialog}>Clear history</button>
  </div>
</header>

<dialog
  class="clear-history-dialog"
  bind:this={clearDialog}
  aria-labelledby="clear-history-heading"
  aria-describedby="clear-history-description"
  oncancel={(event) => { if (clearing) event.preventDefault() }}
>
  <h2 id="clear-history-heading">Clear history</h2>
  <p id="clear-history-description">This permanently deletes all finished searches across all filters. Old job links will stop working. Downloads already queued in SABnzbd will stay there.</p>
  <form onsubmit={clearHistory}>
    {#if clearError}<p class="clear-history-error" role="alert"><EnvironmentText text={clearError} /></p>{/if}
    <div class="clear-history-actions">
      <button type="button" class="button-ghost" onclick={() => clearDialog.close()} disabled={clearing}>Cancel</button>
      <button type="submit" class="clear-history-confirm" disabled={clearing}>{clearing ? 'Clearing…' : 'Clear history'}</button>
    </div>
  </form>
</dialog>

{#if failure}
  <div class="history-error" role="alert">
    <p><EnvironmentText text={failure} /></p>
    <button type="button" class="button-ghost" onclick={() => loadPage(retryCursor)}>Try again</button>
  </div>
{/if}

{#if items.length}
  <div class="history-surface">
    <!-- svelte-ignore a11y_no_redundant_roles (Mobile display overrides can remove native table semantics.) -->
    <table class="history-table" aria-label="Search history" role="table">
      <thead><tr><th scope="col">Search</th><th scope="col">When</th><th scope="col">Outcome</th><th scope="col">SABnzbd</th><th scope="col">Actions</th></tr></thead>
      <!-- svelte-ignore a11y_no_redundant_roles (Keep rowgroup semantics with block layout.) -->
      <tbody role="rowgroup">
        {#each items as { job, sends } (job.id)}
          {@const title = job.query.title?.trim()}
          {@const hasTitle = !!title && title !== job.query.header}
          {@const titleId = `history-title-${job.id}`}
          {@const jobLink = `/jobs/${encodeURIComponent(job.id)}`}
          {@const date = dateParts(job.createdAt)}
          {@const engines = job.status === 'done' ? contributingEngines(job) : []}
          <!-- svelte-ignore a11y_no_redundant_roles (Keep row semantics with grid layout.) -->
          <tr role="row">
            <td class="history-search" role="cell">
              <a id={titleId} class="history-title" class:mono={!hasTitle} href={jobLink}>{hasTitle ? title : job.query.header}</a>
              {#if hasTitle}<code class="history-header muted">{job.query.header}</code>{/if}
            </td>
            <td class="history-date" role="cell">
              <time datetime={job.createdAt}>
                <span>{date.day}</span>
                {#if date.time}<small>{date.time}</small>{/if}
              </time>
            </td>
            <td class="history-outcome" role="cell">
              {#if engines.length}
                <ul class="engine-badges" role="list" aria-label="Engines that found results">
                  {#each engines as engine (engine)}
                    <li class="outcome-badge" data-engine={engine}>{Object.hasOwn(labels, engine) ? labels[engine] : engine}</li>
                  {/each}
                </ul>
              {:else}
                <span class="outcome-badge" data-outcome={job.status}>{outcomeLabels[job.status]}</span>
              {/if}
            </td>
            <td class="history-sends" role="cell">
              {#if sends.length}
                <ul role="list" aria-label="SABnzbd sends">
                  {#each sends as send (send.id)}
                    <li><span>{send.name}</span> <span class="status-pill" data-status={statuses[send.nzoId]?.status ?? send.status}>{sendStatus(send)}</span></li>
                  {/each}
                </ul>
              {:else}<span class="muted">No sends</span>{/if}
            </td>
            <td class="history-actions" role="cell">
              <div class="row-actions">
                <a class="button-ghost" href={jobLink} aria-describedby={titleId}>Open</a>
                <a class="button-ghost" href={repeatSearch(job.query)} aria-describedby={titleId}>Search again</a>
              </div>
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
{:else if !loading && !failure}
  <div class="history-surface"><p class="empty-state" role="status">{appliedFilter ? 'No searches match this filter.' : 'No searches yet. Searches you run show up here.'}</p></div>
{/if}

{#if loading}
  <p class="muted" role="status">Loading history…</p>
{:else if next && !failure}
  <button type="button" class="button-ghost load-more" onclick={() => loadPage(next)}>Load more</button>
{/if}

<style>
  .history-heading { margin-block-end: 16px; }
  .history-heading h1 { margin-block-end: 18px; }
  .history-toolbar {
    display: flex;
    align-items: flex-end;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 12px 20px;
    padding: 12px 16px;
    border: 1px solid var(--line);
    border-radius: var(--panel-radius);
    background: linear-gradient(105deg, var(--surface-subtle), var(--petrol-raised) 68%);
  }
  .history-filter { display: grid; gap: 6px; flex: 1 1 18rem; max-inline-size: 26rem; min-inline-size: 0; }
  .filter-inputs { display: flex; gap: 8px; }
  .filter-inputs input { flex: 1; min-inline-size: 0; background: var(--petrol-raised); }
  .clear-history-trigger { margin-inline-start: auto; color: var(--signal-text); }
  .history-error { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 16px; margin-block-end: 16px; }
  .history-error p { margin: 0; color: var(--signal-text); }
  .clear-history-dialog {
    inline-size: min(28rem, calc(100% - 2rem));
    padding: 1.25rem;
    border: 1px solid var(--line);
    border-radius: var(--panel-radius);
    background: var(--petrol-raised);
    color: var(--bone);
    box-shadow: 0 12px 32px var(--drawer-shadow);
  }
  .clear-history-dialog::backdrop { background: var(--overlay); }
  .clear-history-actions { display: flex; justify-content: flex-end; flex-wrap: wrap; gap: 8px; }
  .clear-history-error, .clear-history-confirm { color: var(--signal-text); }
  .clear-history-confirm { border-color: var(--signal); background: color-mix(in oklch, var(--signal) 12%, var(--petrol-raised)); }
  .history-surface { border: 1px solid var(--line); border-radius: var(--panel-radius); background: var(--petrol-raised); box-shadow: var(--shadow-panel); }
  .history-surface .empty-state { margin: 0; padding: 20px; }
  .history-table { width: 100%; }
  .history-table th, .history-table td { padding: 14px 16px; vertical-align: middle; }
  .history-table th { background: var(--surface-subtle); color: var(--lichen); white-space: nowrap; }
  .history-table th:first-child { width: 34%; border-start-start-radius: calc(var(--panel-radius) - 1px); }
  .history-table th:last-child { border-start-end-radius: calc(var(--panel-radius) - 1px); }
  .history-table tbody tr:last-child td { border-block-end: 0; }
  .history-table td { overflow-wrap: anywhere; }
  .history-table tbody tr:focus-within { background: color-mix(in oklch, var(--action-wash) 30%, var(--petrol-raised)); }
  .history-title { color: var(--action); font-weight: 700; text-decoration-color: color-mix(in oklch, var(--action) 55%, transparent); }
  .history-title:hover, .history-title:focus-visible { text-decoration-color: currentColor; }
  .history-header, .history-date small { display: block; }
  .history-header { margin-block-start: 4px; font-size: var(--t-small); }
  .history-date time { display: block; }
  .history-sends { color: var(--lichen); }
  .engine-badges { display: flex; flex-wrap: wrap; gap: .25rem; list-style: none; margin: 0; padding: 0; }
  .outcome-badge {
    --outcome-color: var(--lichen);
    display: inline-flex;
    align-items: center;
    gap: .375rem;
    padding: .2rem .5rem;
    border: 1px solid color-mix(in oklch, var(--outcome-color) 32%, var(--line));
    border-radius: 999px;
    background: color-mix(in oklch, var(--outcome-color) 12%, var(--petrol-raised));
    color: var(--outcome-color);
    font-size: var(--t-small);
    font-weight: 650;
  }
  .outcome-badge::before { flex: none; inline-size: .375rem; block-size: .375rem; border-radius: 50%; background: currentColor; content: ''; }
  .outcome-badge[data-engine='binsearch'] { --outcome-color: var(--sodium-text); }
  .outcome-badge[data-engine='directsearch'] { --outcome-color: var(--timeline); }
  .outcome-badge[data-engine='easynews'] { --outcome-color: light-dark(#16664c, var(--verdigris)); }
  .outcome-badge[data-engine='nzbindex'] { --outcome-color: var(--action); }
  .outcome-badge[data-engine='nzbking'] { --outcome-color: light-dark(#8a4477, #ed9fce); }
  .outcome-badge[data-outcome='running'] { --outcome-color: var(--timeline); }
  .outcome-badge[data-outcome='cancelled'] { --outcome-color: var(--action); }
  .outcome-badge[data-outcome='failed'] { --outcome-color: light-dark(#b4232d, #ff99a2); }
  .history-sends ul { list-style: none; padding: 0; margin: 0; }
  .history-sends li { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 8px; }
  .history-sends li + li { margin-top: 4px; }
  .history-sends .status-pill { background: color-mix(in oklch, currentColor 9%, var(--petrol-raised)); white-space: normal; }
  .history-sends .status-pill:is([data-status='queued'], [data-status='downloading']) { color: var(--timeline); }
  .history-sends .status-pill[data-status='paused'] { color: var(--sodium-text); }
  .history-actions .row-actions { align-items: stretch; }
  .history-actions a { white-space: nowrap; }
  .load-more { margin-top: 16px; }
  @media (max-width: 1023px) {
    .history-table, .history-table tbody { display: block; }
    .history-table thead { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
    .history-table tbody tr { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 6px 12px; padding: 14px; border-block-end: 1px solid var(--line); }
    .history-table tbody tr:last-child { border-block-end: 0; }
    .history-table td { display: block; padding: 0; border: 0; min-inline-size: 0; }
    .history-search, .history-sends, .history-actions { grid-column: 1 / -1; }
    .history-search { margin-block-end: 4px; }
    .history-date { font-size: var(--t-small); }
    .history-outcome { justify-self: end; }
    .engine-badges { justify-content: flex-end; }
    .history-actions { margin-block-start: 4px; }
  }
  @media (max-width: 639px) {
    .history-toolbar { padding: 12px; }
    .history-heading h1 { margin-block-end: 12px; }
  }
</style>
