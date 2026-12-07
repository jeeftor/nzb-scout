<script lang="ts">
  import type { components } from '../lib/schema'

  type Job = components['schemas']['Job']
  type EngineState = components['schemas']['EngineState']
  type Engine = { name: string; enabled: boolean; disabledReason?: string }

  let {
    job, engines, filter, onFilter,
  }: {
    job: Job
    engines: Engine[]
    filter: string
    onFilter: (name: string) => void
  } = $props()

  const names: Record<string, string> = {
    nzbindex: 'NZBIndex',
    binsearch: 'BinSearch',
    nzbking: 'NZBKing',
    easynews: 'Easynews',
    directsearch: 'Direct search',
  }

  let clock = $state(Date.now())
  let states = $derived(Object.values(job.engines))
  let elapsed = $derived(Math.max(0, ((clock - Date.parse(job.createdAt) || 0)
    - states.reduce((total, engine) => total + engine.durationMs, 0)) / 1000))
  let longest = $derived(Math.max(job.status === 'running' ? elapsed : 0, ...states.map((engine) => engine.durationMs / 1000)))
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
  let firstFound = $derived(lanes.find(({ state }) => state?.status === 'found')?.name)

  $effect(() => {
    if (job.status !== 'running') return
    clock = Date.now()
    const timer = setInterval(() => { clock = Date.now() }, 250)
    return () => clearInterval(timer)
  })

  function duration(seconds: number) {
    return seconds < 60 ? `${Number(seconds.toFixed(1))} s` : `${Math.round(seconds / 60)} min`
  }

  function label(state: EngineState | undefined, reason: string | undefined) {
    if (!state) return reason || 'Not selected for this search'
    switch (state.status) {
      case 'queued': return 'Waiting'
      case 'searching': return `Searching… ${duration(elapsed)}`
      case 'found': return `Found ${state.count} in ${duration(state.durationMs / 1000)}`
      case 'none': return `Nothing found in ${duration(state.durationMs / 1000)}`
      case 'skipped':
        return state.durationMs ? `Stopped${state.error ? ` · ${state.error}` : ''}` : state.error || 'Skipped'
      case 'error': return state.error || 'Search failed. Try again.'
      case 'disabled': return state.error || reason || 'Turned off in settings'
    }
  }

  function width(state: EngineState | undefined) {
    if (!state || ['queued', 'disabled'].includes(state.status) || (state.status === 'skipped' && !state.durationMs)) return '0%'
    const seconds = state.status === 'searching' ? elapsed : state.durationMs / 1000
    return `${Math.min(100, Math.max(3, 100 * seconds / scale))}%`
  }
</script>

{#if lanes.length}
  <section class="sweep" aria-label="Search engines">
    <div class="sweep-lanes">
      {#each lanes as lane (lane.name)}
        <button
          type="button"
          class="lane"
          data-status={lane.state?.status || 'disabled'}
          data-lock={firstFound === lane.name ? 'true' : undefined}
          data-stopped={lane.state?.status === 'skipped' && lane.state.durationMs ? 'true' : undefined}
          aria-pressed={filter === lane.name}
          onclick={() => onFilter(filter === lane.name ? '' : lane.name)}
        >
          <span class="lane-name">{names[lane.name] || lane.name}</span>
          <span class="lane-track" aria-hidden="true"><span class="lane-fill" style:--fill={width(lane.state)}></span></span>
          <span class="lane-status">{label(lane.state, lane.reason)}</span>
        </button>
      {/each}
    </div>
    <div class="lane-axis muted" aria-hidden="true">
      <div class="axis-ticks">
        <span>0 s</span><span>{duration(scale / 3)}</span><span>{duration(scale * 2 / 3)}</span><span>{duration(scale)}</span>
      </div>
    </div>
    <div class="sr-update" aria-live="polite" aria-relevant="additions">
      {#each lanes.filter(({ state }) => state && !['queued', 'searching'].includes(state.status)) as { name, state, reason } (name)}
        <p>{names[name] || name}. {label(state, reason)}</p>
      {/each}
    </div>
  </section>
{/if}

<style>
  .sweep { margin-block: 1.5rem; }
  .lane-axis {
    display: grid;
    grid-template-columns: var(--lane-columns, minmax(7rem, .8fr) minmax(0, 2.2fr) minmax(13rem, 1.2fr));
    gap: var(--lane-gap, .75rem);
    padding: .25rem calc(.5rem + 1px) 0;
    font-size: var(--t-small, .8rem);
  }
  .axis-ticks { grid-column: 2; display: grid; grid-template-columns: repeat(6, minmax(0, 1fr)); white-space: nowrap; }
  .axis-ticks span:first-child { grid-column: 1; }
  .axis-ticks span:nth-child(2) { grid-column: 2 / 4; justify-self: center; }
  .axis-ticks span:nth-child(3) { grid-column: 4 / 6; justify-self: center; }
  .axis-ticks span:last-child { grid-column: 6; justify-self: end; }
  .sr-update { position: absolute; width: 1px; height: 1px; padding: 0; margin: -1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; border: 0; }
  @media (max-width: 639px) {
    .lane-axis { display: none; }
  }
</style>
