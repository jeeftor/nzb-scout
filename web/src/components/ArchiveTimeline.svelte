<script lang="ts">
  import { request } from '../lib/api'
  import type { components } from '../lib/schema'

  type Timeline = components['schemas']['GroupArchiveTimeline']

  let { provider, group, oldestObservedAt, newestObservedAt, refreshToken = 0 }: {
    provider: string
    group: string
    oldestObservedAt?: string
    newestObservedAt?: string
    refreshToken?: number
  } = $props()

  const number = new Intl.NumberFormat()
  const shortMonth = new Intl.DateTimeFormat(undefined, { month: 'short', timeZone: 'UTC' })
  const longMonth = new Intl.DateTimeFormat(undefined, { month: 'long', year: 'numeric', timeZone: 'UTC' })
  const monthLabels = Array.from({ length: 12 }, (_, index) => shortMonth.format(new Date(Date.UTC(2020, index))))
  const dateYear = (date: string | undefined) => Number(date?.slice(0, 4)) || 0

  let opened = $state(false)
  let attempt = $state(0)
  let pending = $state(false)
  let error = $state('')
  let timeline = $state<Timeline>()
  let activePath = ''
  let calendarWidth = $state(0)

  const archiveRequest = $derived({
    path: '/api/v1/providers/' + encodeURIComponent(provider) + '/groups/archive/dates?' + new URLSearchParams({ group }),
    refreshToken,
    attempt,
  })

  const monthCounts = $derived(new Map(timeline?.months.map(({ month, headerCount }) => [month, headerCount])))
  const maxCount = $derived(Math.max(1, ...monthCounts.values()))
  const years = $derived.by(() => {
    const endpoints = [
      dateYear(oldestObservedAt), dateYear(newestObservedAt),
      dateYear(timeline?.earliestObservedAt), dateYear(timeline?.newestObservedAt),
    ].filter(Boolean)
    if (!endpoints.length) return []
    const first = Math.min(...endpoints)
    const last = Math.max(...endpoints)
    return Array.from({ length: last - first + 1 }, (_, index) => last - index)
  })

  const labelEvery = $derived(Math.max(1, Math.ceil(years.length * 42 / Math.max(42, calendarWidth))))

  $effect(() => {
    if (!opened) {
      pending = false
      return
    }
    const { path } = archiveRequest
    const controller = new AbortController()
    queueMicrotask(() => {
      if (!controller.signal.aborted) void load(path, controller.signal)
    })
    return () => controller.abort()
  })

  async function load(path: string, signal: AbortSignal) {
    if (activePath !== path) {
      activePath = path
      timeline = undefined
    }
    pending = true
    error = ''
    let previousIndexed = -1
    try {
      while (!signal.aborted) {
        const result = await request<Timeline>(path, { signal })
        if (signal.aborted) return
        timeline = result
        if (result.indexedChunks >= result.totalChunks) return
        if (result.indexedChunks <= previousIndexed) {
          error = 'The timeline stopped updating. Refresh saved dates to continue.'
          return
        }
        previousIndexed = result.indexedChunks
      }
    } catch (cause) {
      if (!signal.aborted) error = cause instanceof Error ? cause.message : 'Could not load the saved dates.'
    } finally {
      if (!signal.aborted) pending = false
    }
  }

  function monthKey(year: number, index: number) {
    return String(year) + '-' + String(index + 1).padStart(2, '0')
  }

  function monthDescription(year: number, index: number, count: number) {
    return longMonth.format(new Date(Date.UTC(year, index))) + ', ' + number.format(count) +
      (count === 1 ? ' saved header' : ' saved headers')
  }

  function monthShade(count: number) {
    return count ? 8 + Math.round(22 * Math.log1p(count) / Math.log1p(maxCount)) : 0
  }
</script>

<section class="archive-timeline" aria-label="Saved header dates">
  <strong>Saved dates</strong>

  {#if opened && (pending || error)}
    <p class="muted timeline-note" role="status">
      {#if error}{error}
      {:else if timeline}Reading saved dates · {number.format(timeline.indexedChunks)} of {number.format(timeline.totalChunks)} batches
      {:else}Reading saved dates…{/if}
    </p>
  {/if}

  {#if opened && timeline}
    {#if !pending && timeline.indexedChunks < timeline.totalChunks}
      <p class="muted timeline-note">Dates from {number.format(timeline.indexedChunks)} of {number.format(timeline.totalChunks)} batches.</p>
    {/if}
    {#if timeline.earliestObservedAt && timeline.newestObservedAt}
      <dl class="saved-bounds">
        <div><dt>{timeline.indexedChunks < timeline.totalChunks ? 'Earliest read' : 'Earliest saved'}</dt><dd><time datetime={timeline.earliestObservedAt}>{timeline.earliestObservedAt.slice(0, 10)}</time></dd></div>
        <div><dt>{timeline.indexedChunks < timeline.totalChunks ? 'Latest read' : 'Latest saved'}</dt><dd><time datetime={timeline.newestObservedAt}>{timeline.newestObservedAt.slice(0, 10)}</time></dd></div>
      </dl>
    {:else if !pending && !error}
      <p class="muted timeline-note">No saved headers with dates yet.</p>
    {/if}
  {/if}
  <div class="timeline-heading">
    <button type="button" class="button-ghost" aria-expanded={opened} onclick={() => { opened = !opened }}>
      {opened ? 'Hide monthly counts' : 'Show monthly counts'}
    </button>
    {#if opened}
      <p class="muted timeline-note">Highlights show months with saved headers in UTC. A month can be partially archived.</p>
      <button type="button" class="button-ghost" disabled={pending} onclick={() => { attempt++ }}>Refresh saved dates</button>
    {/if}
  </div>
  {#if opened && years.length && timeline?.months.length}
    <div class="calendar" bind:clientWidth={calendarWidth} aria-hidden="true">
      {#each years as year, index (year)}
        {@const last = years.length - 1}
        <div class="calendar-year">
          <span class="year-label" class:first={index === 0} class:last={index === last}>
            {#if index === 0 || index === last || (index % labelEvery === 0 && last - index >= labelEvery)}{year}{/if}
          </span>
          <div class="calendar-months">
            {#each monthLabels as _, monthIndex}
              {@const month = 11 - monthIndex}
              {@const count = monthCounts.get(monthKey(year, month)) ?? 0}
              <span class="calendar-month" class:saved={count > 0} title={monthDescription(year, month, count)}></span>
            {/each}
          </div>
        </div>
      {/each}
    </div>
    <!-- svelte-ignore a11y_no_noninteractive_tabindex (Keyboard users need to reach the scrollable timeline.) -->
    <div class="month-scroll" role="region" aria-label="Saved headers by year and month" tabindex="0">
      <table aria-label="Saved headers by month">
        <thead>
          <tr>
            <th scope="col">Year</th>
            {#each monthLabels as month}
              <th scope="col">{month}</th>
            {/each}
          </tr>
        </thead>
        <tbody>
          {#each years as year (year)}
            <tr>
              <th scope="row">{year}</th>
              {#each monthLabels as _, index}
                {@const count = monthCounts.get(monthKey(year, index)) ?? 0}
                {@const label = monthDescription(year, index, count)}
                <td aria-label={label} title={label}>
                  <span class="month-tile" class:saved={count > 0} style:--month-shade={monthShade(count) + '%'} aria-hidden="true">
                    {count > 0 ? number.format(count) : '—'}
                  </span>
                </td>
              {/each}
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</section>

<style>
  .archive-timeline {
    display: grid;
    gap: .5rem;
    min-inline-size: 0;
    padding-block-start: .75rem;
    margin-block-start: .75rem;
    border-block-start: 1px solid var(--line);
  }

  .timeline-heading {
    margin-block: .375rem;
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: .5rem 1rem;
  }

  .timeline-note { margin: 0; font-size: var(--t-small); }

  .saved-bounds {
    display: flex;
    flex-wrap: wrap;
    gap: .25rem 1rem;
    margin: 0;
    font-size: var(--t-small);
  }

  .saved-bounds dt { color: var(--lichen); }
  .saved-bounds dd { margin: 0; font-weight: 650; }

  .calendar {
    display: flex;
    color: var(--lichen);
    font-size: var(--t-small);
  }

  .calendar-year {
    flex: 1 1 0;
    min-inline-size: 0;
  }

  .year-label {
    position: relative;
    display: block;
    block-size: 1.4rem;
    text-align: center;
  }

  .year-label.first { text-align: start; }
  .year-label.last { text-align: end; }
  .year-label::after {
    content: '';
    position: absolute;
    inset-block-end: .15rem;
    inset-inline-start: 50%;
    block-size: .3rem;
    border-inline-start: 1px solid var(--control-line);
  }

  .calendar-months {
    display: grid;
    grid-template-columns: repeat(12, minmax(0, 1fr));
    block-size: .75rem;
    border-block: 1px solid var(--control-line);
    border-inline-start: 1px solid var(--control-line);
    background: var(--petrol-raised);
  }

  .calendar-year:last-child .calendar-months { border-inline-end: 1px solid var(--control-line); }
  .calendar-month.saved { background: var(--timeline); }

  .month-scroll {
    overflow: auto;
    max-block-size: 24rem;
    border: 1px solid var(--line);
    border-radius: .5rem;
    background: var(--petrol-raised);
  }

  table {
    inline-size: 100%;
    min-inline-size: 41rem;
    border-collapse: separate;
    border-spacing: .125rem;
    font-size: var(--t-small);
    text-align: center;
    white-space: nowrap;
  }

  th, td { background: var(--petrol-raised); padding: 0; }
  th { color: var(--lichen); padding: .25rem; font-weight: 650; }
  thead th { position: sticky; inset-block-start: 0; z-index: 1; }
  th:first-child { position: sticky; inset-inline-start: 0; z-index: 1; }
  thead th:first-child { z-index: 2; }

  .month-tile {
    display: block;
    padding: .2rem .25rem;
    border: 1px solid var(--line);
    border-radius: .25rem;
    background: var(--surface-subtle);
    color: var(--lichen);
  }

  .month-tile.saved {
    background: color-mix(in oklch, var(--timeline) var(--month-shade), var(--surface-subtle));
    color: var(--bone);
    font-weight: 700;
  }
</style>
