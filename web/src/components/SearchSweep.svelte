<script module lang="ts">
  export type DirectScan = {
    scanned: number
    total: number
    archive?: {
      group: string
      match?: { position: string; postedAt: string }
      workers: { first: string; last: string; scanned: number; total: number }[]
    }
  }
</script>

<script lang="ts">
  import binsearchIcon from '../../../assets/search-engines/binsearch.png'
  import easynewsIcon from '../../../assets/search-engines/easynews.png'
  import nzbindexIcon from '../../../assets/search-engines/nzbindex.png'
  import { engineName } from '../lib/engine-name'
  import type { components } from '../lib/schema'

  type Job = components['schemas']['Job']
  type EngineState = components['schemas']['EngineState']
  type Engine = { name: string; enabled: boolean; disabledReason?: string }

  let {
    job, engines, filter, onFilter, scan,
  }: {
    job: Job
    engines: Engine[]
    filter: string
    onFilter: (name: string) => void
    scan?: DirectScan
  } = $props()

  const favicons = new Map([
    ['binsearch', binsearchIcon],
    ['easynews', easynewsIcon],
    ['nzbindex', nzbindexIcon],
  ])

  let clock = $state(Date.now())
  let started = $state<Record<string, number>>({})
  let longest = $derived(Math.max(0, ...Object.entries(job.engines)
    .filter(([name, engine]) => name !== 'directsearch' || engine.status !== 'searching')
    .map(([name, engine]) => engine.status === 'searching' ? elapsed(name) : engine.durationMs / 1000)))
  let scale = $derived([3, 10, 30, 120, 600].find((limit) => longest <= limit) ?? 600)
  let lanes = $derived([
    ...engines.map((engine) => ({
      name: engine.name,
      state: job.engines[engine.name] as EngineState | undefined,
      reason: engine.disabledReason,
    })),
    ...Object.entries(job.engines).filter(([name]) => !engines.some((engine) => name === engine.name))
      .map(([name, state]) => ({ name, state, reason: undefined })),
  ])
  const completedArchiveMatch = $derived(job.engines.directsearch?.status === 'found' ? scan?.archive?.match : undefined)
  const showingWorkerProgress = $derived(!job.query.date && !!scan?.archive?.workers.length &&
    (job.engines.directsearch?.status === 'searching' || !!completedArchiveMatch))
  let firstFound = $state<string>()
  const headers = new Intl.NumberFormat(undefined, { notation: 'compact', maximumFractionDigits: 1 })
  const positions = new Intl.NumberFormat()
  const decimals = { minimumFractionDigits: 1, maximumFractionDigits: 1 }
  const liveHeaders = new Intl.NumberFormat(undefined, { notation: 'compact', ...decimals })
  const liveSeconds = new Intl.NumberFormat(undefined, { useGrouping: false, ...decimals })
  const postDate = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeZone: 'UTC' })
  const postTimestamp = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'long', timeZone: 'UTC' })
  const formatLiveHeaders = (count: number) => (count < 1000 ? positions : liveHeaders).format(count)
  const percent = (scanned: number, total: number) =>
    total > 0 ? Math.min(100, Math.floor(100 * scanned / total)) : 0

  $effect(() => {
    for (const [name, engine] of Object.entries(job.engines)) {
      if (engine.status === 'searching' && started[name] === undefined) started[name] = Date.now()
    }
    firstFound ??= job.hit?.engine ?? lanes.find(({ state }) => state?.status === 'found')?.name
  })

  $effect(() => {
    if (job.status !== 'running') return
    clock = Date.now()
    const timer = setInterval(() => { clock = Date.now() }, 250)
    return () => clearInterval(timer)
  })

  function duration(seconds: number) {
    if (seconds < 60) return `${Number(seconds.toFixed(1))} s`
    const rounded = Math.round(seconds)
    const minutes = Math.floor(rounded / 60)
    const remainder = rounded % 60
    return remainder ? `${minutes} min ${remainder} s` : `${minutes} min`
  }

  function elapsed(name: string) {
    return Math.max(0, (clock - (started[name] ?? clock)) / 1000)
  }

  function scanPercent() {
    return scan ? percent(scan.scanned, scan.total) : 0
  }

  function matchOffset(worker: NonNullable<DirectScan['archive']>['workers'][number]) {
    if (!completedArchiveMatch) return undefined
    const position = BigInt(completedArchiveMatch.position)
    const first = BigInt(worker.first)
    const last = BigInt(worker.last)
    if (position < first || position > last) return undefined
    return last === first ? '50%' : `${100 * Number(position - first) / Number(last - first)}%`
  }

  function label(name: string, state: EngineState | undefined, reason: string | undefined) {
    if (!state) return reason || 'Not selected for this search'
    switch (state.status) {
      case 'queued': return 'Waiting'
      case 'searching':
        if (name === 'directsearch') {
          if (!job.query.date) {
            const scope = scan?.total ? ` · ${headers.format(scan.total)} in scope` : ''
            return `Searching local headers${scope} · ${duration(elapsed(name))}`
          }
          if (scan?.total) return `Scanning ${scanPercent()}% of ${headers.format(scan.total)} positions`
          return `Locating the date range… ${duration(elapsed(name))}`
        }
        return `Searching… ${duration(elapsed(name))}`
      case 'found': {
        const date = name === 'directsearch' && completedArchiveMatch?.postedAt
        return `Found ${state.count} in ${duration(state.durationMs / 1000)}${date ? ` · ${postDate.format(new Date(date))}` : ''}`
      }
      case 'none': return `Nothing found in ${duration(state.durationMs / 1000)}`
      case 'skipped':
        return state.durationMs ? `Stopped${state.error ? ` · ${state.error}` : ''}` : state.error || 'Skipped'
      case 'error': return state.error || 'Search failed. Try again.'
      case 'disabled': return state.error || reason || 'Turned off in settings'
    }
  }

  function width(name: string, state: EngineState | undefined) {
    if (!state || ['queued', 'disabled'].includes(state.status) || (state.status === 'skipped' && !state.durationMs)) return '0%'
    if (name === 'directsearch' && state.status === 'searching') {
      if (job.query.date && scan?.total) return `${scanPercent()}%`
      return '30%'
    }
    const seconds = state.status === 'searching' ? elapsed(name) : state.durationMs / 1000
    return `${Math.min(100, Math.max(3, 100 * seconds / scale))}%`
  }
</script>

{#if lanes.length}
  <section class="sweep" aria-label="Search engine activity">
    <div class="sweep-lanes">
      {#each lanes as lane (lane.name)}
        {@const favicon = favicons.get(lane.name)}
        {@const directActive = lane.name === 'directsearch' && lane.state?.status === 'searching'}
        {@const localActive = directActive && !job.query.date}
        <button
          type="button"
          class="lane"
          data-status={lane.state?.status || 'disabled'}
          data-lock={firstFound === lane.name ? 'true' : undefined}
          data-stopped={lane.state?.status === 'skipped' && lane.state.durationMs ? 'true' : undefined}
          aria-pressed={filter === lane.name}
          onclick={() => onFilter(filter === lane.name ? '' : lane.name)}
        >
          <span class="lane-name">
            {#if favicon}<img class="lane-icon" src={favicon} alt="" width="20" height="20" />{/if}
            {engineName(lane.name)}
          </span>
          {#if lane.name === 'directsearch' && showingWorkerProgress && scan?.archive}
            <span class="worker-track" aria-hidden="true">
              {#each scan.archive.workers as worker, i (worker.first)}
                {@const offset = matchOffset(worker)}
                <span
                  class="worker-span"
                  style:flex-grow={worker.total}
                  style:--worker-progress={`${percent(worker.scanned, worker.total)}%`}
                  title={`Worker ${i + 1} · ${scan.archive.group} · articles ${positions.format(BigInt(worker.first))} to ${positions.format(BigInt(worker.last))} · ${positions.format(worker.scanned)} of ${positions.format(worker.total)} headers`}
                >
                  <span class="worker-fill"></span>
                  {#if offset && completedArchiveMatch}
                    <span class="worker-hit" style:left={offset}
                      title={`Matched article ${positions.format(BigInt(completedArchiveMatch.position))} · Posted ${postTimestamp.format(new Date(completedArchiveMatch.postedAt))}`}
                    ><span></span></span>
                  {:else if localActive}
                    <span class="worker-pointer"></span>
                  {/if}
                </span>
              {/each}
            </span>
          {:else if localActive}
            <span class="local-spinner" aria-hidden="true"></span>
          {:else}
            <span class="lane-track" class:elapsed-track={!directActive} class:indeterminate={directActive && !scan?.total} aria-hidden="true"><span class="lane-fill" style:--fill={width(lane.name, lane.state)}></span></span>
          {/if}
          <span
            class="lane-status"
            title={localActive && scan?.archive?.workers.length
              ? `${positions.format(scan.scanned)} of ${positions.format(scan.total)} headers searched`
              : lane.name === 'directsearch' && completedArchiveMatch
                ? postTimestamp.format(new Date(completedArchiveMatch.postedAt))
                : undefined}
          >
            {#if localActive && scan?.archive?.workers.length}
              <span class="archive-progress">
                <span class="archive-metric">
                  <span class="archive-value">
                    <span aria-hidden="true" class="archive-reserve">{formatLiveHeaders(scan.total)}</span>
                    <span>{formatLiveHeaders(scan.scanned)}</span>
                  </span> of {formatLiveHeaders(scan.total)} headers
                </span>
                <span class="archive-metric">· <span class="archive-value">
                  <span aria-hidden="true" class="archive-reserve">100%</span>
                  <span>{scanPercent()}%</span>
                </span></span>
                <span class="archive-metric">· {liveSeconds.format(elapsed(lane.name))} s</span>
              </span>
            {:else}
              {label(lane.name, lane.state, lane.reason)}
            {/if}
          </span>
        </button>
      {/each}
    </div>
    {#if !showingWorkerProgress}
      <div class="lane-axis muted" aria-hidden="true">
        <div class="axis-ticks">
          <span>0 s</span><span>{duration(scale / 3)}</span><span>{duration(scale * 2 / 3)}</span><span>{duration(scale)}</span>
        </div>
      </div>
    {/if}
    <div class="sr-update" aria-live="polite" aria-relevant="additions">
      {#each lanes.filter(({ state }) => state && !['queued', 'searching'].includes(state.status)) as { name, state, reason } (name)}
        <p>{engineName(name)}. {label(name, state, reason)}</p>
      {/each}
    </div>
  </section>
{/if}

<style>
  .sweep {
    padding: 0 clamp(.625rem, 1.75vw, 1rem) .625rem;
  }
  .lane-name { display: inline-flex; align-items: center; gap: .375rem; }
  .lane-icon { flex: none; padding: 2px; border-radius: 4px; background: #fff; }
  .sweep-lanes { border-block-start: 1px solid var(--line); }
  .lane-track.elapsed-track { background-image: linear-gradient(to right, transparent calc(100% - 1px), var(--control-line) 0); background-size: calc(100% / 3) 100%; }
  .lane:is([data-status="skipped"], [data-status="disabled"]) .elapsed-track { background-image: none; }
  .archive-progress {
    display: inline-flex;
    align-items: baseline;
    flex-wrap: wrap;
    gap: 0 .3em;
    font-variant-numeric: tabular-nums;
  }
  .archive-metric { white-space: nowrap; }
  .archive-value { display: inline-grid; }
  .archive-value > span { grid-area: 1 / 1; justify-self: end; }
  .archive-reserve { visibility: hidden; }
  .worker-track {
    display: flex;
    gap: 4px;
    width: 100%;
    align-items: center;
  }
  .worker-span {
    position: relative;
    flex-basis: 0;
    min-width: 8px;
    height: .5rem;
    background: var(--line);
    border-radius: 2px;
  }
  .worker-fill {
    position: absolute;
    inset: 0 auto 0 0;
    width: var(--worker-progress);
    background: var(--timeline);
    border-radius: inherit;
  }
  .worker-hit {
    position: absolute;
    top: -.875rem;
    width: 1rem;
    height: 1.5rem;
    transform: translateX(-50%);
  }
  .worker-hit span {
    position: absolute;
    left: 50%;
    top: .125rem;
    width: .75rem;
    height: .875rem;
    transform: translateX(-50%);
    background: var(--verdigris);
    clip-path: polygon(35% 0, 65% 0, 65% 55%, 100% 55%, 50% 100%, 0 55%, 35% 55%);
  }
  .worker-pointer {
    position: absolute;
    top: -3px;
    bottom: -3px;
    left: var(--worker-progress);
    width: 2px;
    background: currentColor;
    transform: translateX(-1px);
  }
  .local-spinner {
    justify-self: center;
    align-self: center;
    width: 1rem;
    height: 1rem;
    border: 2px solid var(--control-line);
    border-block-start-color: currentColor;
    border-radius: 50%;
    animation: spin 900ms linear infinite;
  }
  @keyframes spin { to { transform: rotate(360deg); } }
  .indeterminate { overflow: hidden; }
  .indeterminate .lane-fill { animation: lookup 1.4s ease-in-out infinite alternate; }
  @keyframes lookup {
    from { transform: translateX(0); }
    to { transform: translateX(233.33%); }
  }
  .lane-axis {
    display: grid;
    grid-template-columns: var(--lane-columns, minmax(7rem, .8fr) minmax(0, 2.2fr) minmax(13rem, 1.2fr));
    gap: var(--lane-gap, .75rem);
    padding: .5rem calc(.5rem + 1px) .125rem;
    font-size: var(--t-small, .8rem);
  }
  .axis-ticks { grid-column: 2; display: grid; grid-template-columns: repeat(6, minmax(0, 1fr)); white-space: nowrap; }
  .axis-ticks span:first-child { grid-column: 1; }
  .axis-ticks span:nth-child(2) { grid-column: 2 / 4; justify-self: center; }
  .axis-ticks span:nth-child(3) { grid-column: 4 / 6; justify-self: center; }
  .axis-ticks span:last-child { grid-column: 6; justify-self: end; }
  .sr-update { position: absolute; width: 1px; height: 1px; padding: 0; margin: -1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; border: 0; }
  @media (prefers-reduced-motion: reduce) {
    .local-spinner { animation: none; }
    .indeterminate .lane-fill { animation: none; left: 35%; }
  }
  @media (max-width: 639px) {
    .worker-track, .local-spinner { grid-column: 1 / -1; grid-row: 2; }
    .lane-axis { grid-template-columns: minmax(0, 1fr); padding-inline: calc(.25rem + 1px); }
    .axis-ticks { grid-column: 1; }
  }
</style>
