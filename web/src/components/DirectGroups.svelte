<script lang="ts">
  import EnvironmentText from './EnvironmentText.svelte'
  import ArchiveTimeline from './ArchiveTimeline.svelte'
  import ArchiveCoverage from './ArchiveCoverage.svelte'
  import ArchiveIndex from './ArchiveIndex.svelte'
  import CoverageGrid from './CoverageGrid.svelte'
  import { onDestroy } from 'svelte'
  import { HTTPError, post, request } from '../lib/api'
  import type { components } from '../lib/schema'

  type ArchiveDataset = components['schemas']['HeaderArchiveInventory']['datasets'][number]
  type SavedRange = ArchiveDataset['savedRanges'][number]
  type Provider = components['schemas']['ProviderInfo']
  type Coverage = components['schemas']['GroupCoverage']
  type HeaderSample = components['schemas']['GroupHeaderSample']
  type Check = { state: 'checking' } | { state: 'ready'; coverage: Coverage } | { state: 'failed'; message: string }
  type Sample = { state: 'sampling' } | { state: 'ready'; result: HeaderSample } | { state: 'failed'; message: string }

  type ArchiveProgress = components['schemas']['GroupArchiveStatus']
  type IndexStatus = components['schemas']['GroupIndexStatus']
  type ArchiveSample = { at: number; headers: number }
  type ArchiveEvent = NonNullable<ArchiveProgress['events']>[number]
  type ArchiveWorker = NonNullable<ArchiveProgress['workerStates']>[number]
  type ArchiveAction = 'recent' | 'older' | 'all' | 'catchUp' | 'cancel' | 'retryFailed' | 'speed'

  let {
    id, groups, editable, workspace = false, entry = $bindable(), provider, providerProblem, onChange, archiveAvailable = false, archiveDatasets = [], indexAvailable = false, autoIndex = false, onArchiveInventoryChange,
  }: {
    id: string
    groups: string[]
    editable: boolean
    workspace?: boolean
    entry: string
    provider: Provider | undefined
    providerProblem: string
    archiveAvailable?: boolean
    archiveDatasets?: ArchiveDataset[]
    indexAvailable?: boolean
    autoIndex?: boolean
    onArchiveInventoryChange?: (finished: boolean) => void
    onChange: (groups: string[]) => void
  } = $props()

  const maxGroups = 32
  const groupName = /^[A-Za-z0-9_+-]+(?:\.[A-Za-z0-9_+-]+)*$/
  const articleCount = new Intl.NumberFormat()
  const runPercentage = new Intl.NumberFormat(undefined, { style: 'percent', maximumFractionDigits: 2 })
  const measurement = new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 })
  const sampleSizes = [1000, 5000, 10000]
  let checks = $state<Record<string, Check>>({})
  let samples = $state<Record<string, Sample>>({})
  let sampleSizesByGroup = $state<Record<string, number>>({})
  const archiveSizes = [10000, 100000, 1000000]
  // Auto adapts the session count; fixed values map to the API's worker count.
  const archiveSpeeds = ['auto', 1, 2, 3, 4, 6, 8]
  // Stable empties keep downstream $derived binning from recomputing every poll.
  const noSavedRanges: ArchiveDataset['savedRanges'] = []
  const noFailedRanges: NonNullable<ArchiveProgress['failedRanges']> = []
  const lifetime = new AbortController()
  const archivePolls = new Map<string, symbol>()
  let archives = $state<Record<string, ArchiveProgress>>({})
  // Receipt time of each status snapshot so retry countdowns can tick down
  // between polls.
  let archiveReceivedAt = $state<Record<string, number>>({})
  let workerNow = $state(Date.now())
  let archiveSamples = $state<Record<string, ArchiveSample[]>>({})
  let indexStatuses = $state<Record<string, IndexStatus | undefined>>({})
  let archiveSizesByGroup = $state<Record<string, number>>({})
  let archiveSpeedsByGroup = $state<Record<string, string>>({})
  let timelineRefreshes = $state<Record<string, number>>({})
  let archiveActions = $state<Record<string, ArchiveAction>>({})
  let archiveErrors = $state<Record<string, string>>({})
  let archiveStatusErrors = $state<Record<string, string>>({})
  let inputError = $state('')
  let archiveAllDialog = $state<HTMLDialogElement>()
  let archiveAllGroup = $state('')
  let archiveAllMissing = $state<bigint>()

  onDestroy(() => lifetime.abort())

  const savedGroupKey = $derived([...new Set(groups)].join(','))
  const runningArchiveGroup = $derived.by(() => {
    const providerName = provider?.name
    return providerName ? groups.find((group) => archives[checkKey(providerName, group)]?.state === 'running') : undefined
  })
  const busyArchiveGroup = $derived.by(() => {
    const providerName = provider?.name
    return runningArchiveGroup ?? (providerName ? groups.find((group) => !!archiveActions[checkKey(providerName, group)]) : undefined)
  })

  $effect(() => {
    if ((!workspace && editable) || !provider?.name || providerProblem || !savedGroupKey) return
    const names = savedGroupKey.split(',')
    const controller = new AbortController()
    queueMicrotask(async () => {
      for (const name of names) {
        if (controller.signal.aborted) return
        await checkCoverage(name, controller.signal)
      }
    })
    return () => controller.abort()
  })

  // Tick once a second while any run is active so worker retry countdowns
  // stay live between status polls.
  $effect(() => {
    if (!runningArchiveGroup) return
    const timer = setInterval(() => { workerNow = Date.now() }, 1000)
    return () => clearInterval(timer)
  })

  $effect(() => {
    if (!archiveAvailable || !provider?.name || providerProblem || !savedGroupKey) return
    const providerName = provider.name
    const names = savedGroupKey.split(',')
    const interval = runningArchiveGroup ? 1500 : 5000
    const controller = new AbortController()
    let timer: ReturnType<typeof setTimeout>
    async function poll(initial = false) {
      if (initial || !document.hidden) {
        for (const group of names) {
          if (controller.signal.aborted) return
          await refreshArchive(providerName, group, controller.signal)
        }
      }
      if (!controller.signal.aborted) timer = setTimeout(poll, interval)
    }
    queueMicrotask(() => { void poll(true) })
    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  })

  const rows = $derived.by(() => {
    const occurrences = new Map<string, number>()
    return groups.map((name) => {
      const count = occurrences.get(name) ?? 0
      occurrences.set(name, count + 1)
      return { name, key: `${count}:${name}` }
    })
  })

  function addGroups() {
    const names = entry.split(',').map((name) => name.trim()).filter(Boolean)
    if (!names.length) return
    if (names.some((name) => name.length > 255 || !groupName.test(name))) {
      inputError = 'Enter valid newsgroup names separated by commas.'
      return
    }
    const additions = [...new Set(names)].filter((name) => !groups.includes(name))
    if (groups.length + additions.length > maxGroups) {
      inputError = 'You can add up to 32 newsgroups.'
      return
    }
    onChange([...groups, ...additions])
    entry = ''
    inputError = ''
  }

  function moveGroup(index: number, destination: number) {
    if (destination < 0 || destination >= groups.length) return
    const updated = [...groups]
    const [group] = updated.splice(index, 1)
    updated.splice(destination, 0, group)
    onChange(updated)
  }

  function checkKey(name: string, group: string) {
    return JSON.stringify([name, group])
  }

  async function checkCoverage(group: string, signal = lifetime.signal) {
    if (!provider || providerProblem || signal.aborted) return
    const name = provider.name
    const key = checkKey(name, group)
    if (checks[key]?.state === 'checking') return
    checks[key] = { state: 'checking' }
    try {
      const coverage = await request<Coverage>(`/api/v1/providers/${encodeURIComponent(name)}/groups/coverage`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ group }),
        signal,
      })
      if (!signal.aborted) checks[key] = { state: 'ready', coverage }
    } catch (error) {
      if (signal.aborted) {
        delete checks[key]
        return
      }
      let message = error instanceof Error ? error.message : 'Could not check group coverage.'
      if (error instanceof HTTPError && !error.problem && [502, 504].includes(error.status)) {
        message = `The coverage request returned HTTP ${error.status} without details. Check the nzb-scout and reverse proxy logs.`
      }
      checks[key] = { state: 'failed', message }
    }
  }

  async function sampleHeaders(group: string, positions: number) {
    if (!provider || providerProblem) return
    const name = provider.name
    const key = checkKey(name, group)
    samples[key] = { state: 'sampling' }
    try {
      const result = await post<HeaderSample>(`/api/v1/providers/${encodeURIComponent(name)}/groups/sample`, { group, positions })
      samples[key] = { state: 'ready', result }
    } catch (error) {
      let message = error instanceof Error ? error.message : 'Could not sample group headers.'
      if (error instanceof HTTPError && !error.problem && [502, 504].includes(error.status)) {
        message = `The sampling request returned HTTP ${error.status} without details. Check the nzb-scout and reverse proxy logs.`
      }
      samples[key] = { state: 'failed', message }
    }
  }

  function archivePath(providerName: string, group: string) {
    return `/api/v1/providers/${encodeURIComponent(providerName)}/groups/archive?${new URLSearchParams({ group })}`
  }

  function archiveSpeedPath(providerName: string, group: string) {
    return `/api/v1/providers/${encodeURIComponent(providerName)}/groups/archive/speed?${new URLSearchParams({ group })}`
  }

  function applyArchiveStatus(key: string, result: ArchiveProgress) {
    const previous = archives[key]
    archives[key] = result
    archiveReceivedAt[key] = Date.now()
    if (result.state === 'running') {
      // Sample cumulative headers on each status poll for the throughput graph.
      if (previous?.state !== 'running' || previous.startedAt !== result.startedAt) archiveSamples[key] = []
      const samples = (archiveSamples[key] ??= [])
      const headers = result.fetchedHeaders
      const at = Date.now()
      const last = samples[samples.length - 1]
      if (last && headers < last.headers) {
        // The counter rolled back (new run or reused batches); restart the series.
        archiveSamples[key] = [{ at, headers }]
      } else {
        samples.push({ at, headers })
        if (samples.length > 240) samples.splice(0, samples.length - 240)
      }
    }
    const finished = result.state !== 'idle' && result.state !== 'running'
    const newResult = previous?.state !== result.state || previous.startedAt !== result.startedAt
    if ((finished && newResult) || (previous?.state === 'running' && result.state === 'idle')) {
      timelineRefreshes[key] = (timelineRefreshes[key] ?? 0) + 1
      onArchiveInventoryChange?.(true)
    } else if (result.state === 'running' && result.scannedPositions > 0) {
      onArchiveInventoryChange?.(false)
    }
  }

  async function refreshArchive(providerName: string, group: string, signal: AbortSignal) {
    const key = checkKey(providerName, group)
    if (signal.aborted || archiveActions[key] || archivePolls.has(key)) return
    const poll = Symbol()
    archivePolls.set(key, poll)
    try {
      const result = await request<ArchiveProgress>(archivePath(providerName, group), { signal })
      if (signal.aborted || archivePolls.get(key) !== poll) return
      applyArchiveStatus(key, result)
      delete archiveStatusErrors[key]
    } catch (error) {
      if (signal.aborted || archivePolls.get(key) !== poll) return
      archiveStatusErrors[key] = error instanceof Error ? error.message : 'Could not read archive status.'
    } finally {
      if (archivePolls.get(key) === poll) archivePolls.delete(key)
    }
  }

  async function changeArchive(group: string, action: ArchiveAction, positions?: number) {
    if (!archiveAvailable || !provider || providerProblem) return
    const providerName = provider.name
    const key = checkKey(providerName, group)
    if (archiveActions[key]) return
    if (action !== 'cancel' && busyArchiveGroup) return

    // A status response started before the action must not replace its result.
    archivePolls.delete(key)
    archiveActions[key] = action
    delete archiveErrors[key]
    try {
      const speed = archiveSpeedsByGroup[key] ?? 'auto'
      const speedBody = speed === 'auto' ? { auto: true } : { workers: Number(speed) }
      const target = action === 'all' ? { all: true }
        : action === 'catchUp' ? { catchUp: true }
        : action === 'retryFailed' ? { retryFailed: true }
        : { positions, ...(action === 'older' ? { older: true } : {}) }
      const result = await request<ArchiveProgress>(archivePath(providerName, group), {
        method: action === 'cancel' ? 'DELETE' : 'POST',
        signal: lifetime.signal,
        ...(action !== 'cancel' ? {
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ ...target, ...speedBody }),
        } : {}),
      })
      applyArchiveStatus(key, result)
      delete archiveStatusErrors[key]
    } catch (error) {
      if (lifetime.signal.aborted) return
      archiveErrors[key] = error instanceof Error ? error.message : 'Could not update the header archive.'
    } finally {
      delete archiveActions[key]
    }
  }

  // The selector shows the server-confirmed mode while a run is active and
  // the remembered choice otherwise. Return the option's own value: Svelte
  // matches select values strictly, so the string "6" would not select 6.
  function archiveSpeedValue(providerGroup: string, archive: ArchiveProgress | undefined) {
    const confirmed = archive?.state === 'running' ? archive.speed : undefined
    const choice = confirmed ?? archiveSpeedsByGroup[providerGroup] ?? 'auto'
    return archiveSpeeds.find((speed) => String(speed) === choice) ?? 'auto'
  }

  async function changeArchiveSpeed(group: string, speed: string) {
    if (!archiveAvailable || !provider || providerProblem) return
    const providerName = provider.name
    const key = checkKey(providerName, group)
    if (archiveActions[key]) return
    if (archives[key]?.state !== 'running') {
      archiveSpeedsByGroup[key] = speed
      return
    }
    archivePolls.delete(key)
    archiveActions[key] = 'speed'
    delete archiveErrors[key]
    try {
      const result = await request<ArchiveProgress>(archiveSpeedPath(providerName, group), {
        method: 'POST',
        signal: lifetime.signal,
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(speed === 'auto' ? { auto: true } : { workers: Number(speed) }),
      })
      applyArchiveStatus(key, result)
      delete archiveStatusErrors[key]
      // Keep the choice for the next run in sync with the confirmed mode.
      if (result.speed) archiveSpeedsByGroup[key] = result.speed
    } catch (error) {
      if (lifetime.signal.aborted) return
      archiveErrors[key] = error instanceof Error ? error.message : 'Could not change the fetch speed.'
    } finally {
      delete archiveActions[key]
    }
  }

  function confirmArchiveAll(group: string, missing?: bigint) {
    archiveAllGroup = group
    archiveAllMissing = missing
    archiveAllDialog?.showModal()
  }

  function startArchiveAll(event: SubmitEvent) {
    event.preventDefault()
    archiveAllDialog?.close()
    void changeArchive(archiveAllGroup, 'all')
  }

  function formatArchiveElapsed(milliseconds: number) {
    const seconds = Math.floor(milliseconds / 1000)
    if (seconds < 60) return measurement.format(milliseconds / 1000) + ' s'
    const minutes = Math.floor(seconds / 60)
    return `${minutes}m ${String(seconds % 60).padStart(2, '0')}s`
  }

  // Short label for the run's lifecycle stage, shown near the progress
  // readout while a run is active.
  function archivePhaseLabel(phase: string | undefined) {
    switch (phase) {
      case 'connecting': return 'Connecting to the provider'
      case 'reconciling': return 'Reconciling saved ranges'
      case 'checkingSaved': return 'Checking saved batches'
      case 'fetching': return 'Fetching batches'
      case 'finishing': return 'Finishing the last batches'
      default: return ''
    }
  }

  // One compact line per chunk lifecycle event for the live activity feed.
  // Positions stay strings end to end because they can exceed 2^53.
  function archiveEventLine(event: ArchiveEvent) {
    const time = event.at ? new Date(event.at).toLocaleTimeString([], { hour12: false }) : ''
    const range = `${event.first}–${event.last}`
    switch (event.kind) {
      case 'started':
        return `${time} start ${range}`
      case 'completed':
        return `${time} done ${range} · ${articleCount.format(event.headers ?? 0)} headers in ${formatArchiveElapsed(event.durationMs ?? 0)}`
      case 'deferred':
        return `${time} deferred ${range} · retry ${event.attempt ?? '?'} in ${formatArchiveElapsed(event.backoffMs ?? 0)} · ${event.error ?? 'transient error'}`
      case 'failed':
        return `${time} failed ${range} · ${event.error ?? 'fetch failed'}`
      case 'subdivided': {
        const halves = (event.halves ?? []).map(half => `${half.first}–${half.last}`).join(', ')
        return `${time} subdivided ${range}${halves ? ` → ${halves}` : ''}`
      }
      default:
        return `${time} ${event.kind} ${range}`
    }
  }

  // Short label for a fetch worker's stage in the per-worker status strip.
  function archiveWorkerStageLabel(stage: string) {
    switch (stage) {
      case 'waiting': return 'waiting for a batch'
      case 'connecting': return 'connecting'
      case 'fetching': return 'fetching'
      case 'writing': return 'writing batch'
      case 'retiring': return 'retiring'
      default: return stage
    }
  }

  // One compact line per fetch worker: stage, attached chunk bounds, and
  // deferred-retry detail carried over from the chunk's previous attempt.
  function archiveWorkerLine(worker: ArchiveWorker, receivedAt: number, now: number) {
    const parts = [`worker ${worker.id}`, archiveWorkerStageLabel(worker.stage)]
    if (worker.first && worker.last) parts.push(`${worker.first}–${worker.last}`)
    if (worker.attempt && worker.attempt > 1) parts.push(`attempt ${worker.attempt}`)
    if (worker.lastError) parts.push(worker.lastError)
    return parts.join(' · ')
  }

  function formatArchiveEstimate(milliseconds: number) {
    if (milliseconds < 60_000) return '<1 min'
    const minutes = Math.ceil(milliseconds / 60_000)
    if (minutes < 60) return `${articleCount.format(minutes)} min`
    const hours = Math.floor(minutes / 60)
    if (hours < 24) return `${hours}h ${minutes % 60}m`
    return `${articleCount.format(Math.floor(hours / 24))}d ${hours % 24}h`
  }

  function retentionStatus(coverage: Coverage | undefined, savedRanges: SavedRange[]) {
    if (!coverage?.firstArticle || !coverage.lastArticle) return
    const first = BigInt(coverage.firstArticle)
    const last = BigInt(coverage.lastArticle)
    if (last < first) return
    const total = last - first + 1n
    let saved = 0n
    let lastSaved = first - 1n
    for (const range of savedRanges) {
      const start = BigInt(range.first)
      const end = BigInt(range.last)
      if (end < first) continue
      if (start > last) break
      const clippedStart = start < first ? first : start
      const clippedEnd = end > last ? last : end
      saved += clippedEnd - clippedStart + 1n
      lastSaved = clippedEnd
    }
    const missing = total - saved
    return {
      missing,
      share: Number(saved * 10000n / total) / 10000,
      quickCatchUp: saved > 0n && missing === last - lastSaved && missing <= 100000n,
    }
  }

  const compactRate = new Intl.NumberFormat(undefined, { notation: 'compact', maximumFractionDigits: 1 })

  function formatRatePerMinute(rate: number) {
    return compactRate.format(Math.round(rate)) + '/min'
  }

  function formatElapsed(ms: number) {
    const totalSeconds = Math.max(0, Math.round(ms / 1000))
    const hours = Math.floor(totalSeconds / 3600)
    const minutes = Math.floor((totalSeconds % 3600) / 60)
    const seconds = totalSeconds % 60
    const pad = (value: number) => String(value).padStart(2, '0')
    return hours > 0 ? `${hours}:${pad(minutes)}:${pad(seconds)}` : `${minutes}:${pad(seconds)}`
  }

  function sampleRate(earlier: ArchiveSample | undefined, later: ArchiveSample | undefined) {
    if (!earlier || !later || earlier.at >= later.at) return
    return (later.headers - earlier.headers) * 60_000 / (later.at - earlier.at)
  }

  // Headers-per-minute between consecutive status polls, plotted as a chart
  // with labeled axes. viewBox is 640x140; the SVG scales to the card width.
  function throughputGraph(samples: ArchiveSample[]) {
    const rates: { x0: number; x: number; y: number }[] = []
    for (let index = 1; index < samples.length; index++) {
      const rate = sampleRate(samples[index - 1], samples[index])
      if (rate === undefined) continue
      rates.push({ x0: samples[index - 1].at, x: samples[index].at, y: rate })
    }
    if (rates.length < 2) return
    const start = rates[0].x
    const end = rates[rates.length - 1].x
    const span = Math.max(1, end - start)
    const peak = Math.max(...rates.map((rate) => rate.y), 1)
    const left = 78
    const top = 10
    const width = 640 - left - 25
    const height = 140 - top - 24
    const px = (x: number) => left + ((x - start) / span) * width
    const py = (y: number) => top + height - (y / peak) * height
    const baseline = top + height
    const bars = rates.map((rate) => ({
      x: px(rate.x0),
      width: Math.max(1, px(rate.x) - px(rate.x0)),
      y: py(rate.y),
      height: Math.max(0, baseline - py(rate.y)),
    }))
    const yTicks = [0, 0.25, 0.5, 0.75, 1].map((fraction) => ({ value: peak * fraction, y: py(peak * fraction) }))
    const xTicks = [start, start + span / 2, end].map((at) => ({ at, x: px(at) }))
    return { bars, yTicks, xTicks, start, latest: rates[rates.length - 1].y, peak, elapsed: end - start }
  }

  function formatSampleSize(bytes: number) {
    const units = ['B', 'kB', 'MB', 'GB', 'TB', 'PB']
    let unit = 0
    while (bytes >= 1000 && unit < units.length - 1) {
      bytes /= 1000
      unit += 1
    }
    return `${measurement.format(bytes)} ${units[unit]}`
  }
</script>

{#snippet sampleControls(name: string, providerGroup: string, sample: Sample | undefined, positions: number)}
  <p class="muted">Measure headers from the most recent article positions. The sample saves no headers.</p>
  <div class="sample-controls">
    <label>
      Article positions
      <select
        value={positions}
        disabled={!provider || !!providerProblem || sample?.state === 'sampling'}
        onchange={(event) => { sampleSizesByGroup[providerGroup] = Number(event.currentTarget.value) }}
      >
        {#each sampleSizes as size (size)}
          <option value={size}>{articleCount.format(size)}</option>
        {/each}
      </select>
    </label>
    <button
      type="button"
      class="button-ghost"
      aria-label={`Run sample for ${name}`}
      disabled={!provider || !!providerProblem || sample?.state === 'sampling'}
      onclick={() => { void sampleHeaders(name, positions) }}
    >Run sample</button>
  </div>
  <div class:check-result={!!sample} aria-live="polite">
    {#if sample?.state === 'sampling'}
      <p class="muted">Sampling recent headers…</p>
    {:else if sample?.state === 'failed'}
      <p class="failed"><EnvironmentText text={sample.message} /></p>
    {:else if sample?.state === 'ready'}
      {@const { estimatedArticles, sampledPositions, headerCount, serializedBytes, durationMs } = sample.result}
      {@const bytesPerRow = headerCount > 0 ? serializedBytes / headerCount : 0}
      <dl>
        <div><dt>Positions scanned</dt><dd>{articleCount.format(sampledPositions)}</dd></div>
        <div><dt>Usable headers</dt><dd>{articleCount.format(headerCount)}</dd></div>
        <div><dt>Sample size</dt><dd>{formatSampleSize(serializedBytes)}</dd></div>
        {#if headerCount > 0}
          <div><dt>Average per header</dt><dd>{measurement.format(bytesPerRow)} B</dd></div>
          {#if estimatedArticles > 0}
            <div><dt>Estimated group size</dt><dd>≈ {formatSampleSize(bytesPerRow * estimatedArticles)}</dd></div>
          {/if}
        {/if}
        <div><dt>Elapsed time</dt><dd>{durationMs < 1000 ? `${articleCount.format(durationMs)} ms` : `${measurement.format(durationMs / 1000)} s`}</dd></div>
      </dl>
      {#if headerCount === 0}
        <p class="muted">The sample contained no usable headers.</p>
      {:else}
        <p class="muted">Sizes use uncompressed JSONL and exclude search indexes.</p>
      {/if}
    {/if}
  </div>
{/snippet}

<div class="group-editor" class:archive-workspace={!editable}>
  {#if editable}
    <div class="entry">
      <input
        {id}
        type="text"
        class="mono"
        placeholder="alt.binaries.example"
        aria-describedby={`${id}-source`}
        aria-invalid={inputError ? true : undefined}
        spellcheck="false"
        autocapitalize="off"
        autocomplete="off"
        bind:value={entry}
        oninput={() => { inputError = '' }}
        onkeydown={(event) => {
          if (event.key !== 'Enter' || event.isComposing) return
          event.preventDefault()
          addGroups()
        }}
      />
      <button type="button" class="button-ghost" aria-label="Add groups" disabled={!entry.trim()} onclick={addGroups}>Add</button>
    </div>
    {#if inputError}<p class="failed" role="alert">{inputError}</p>{/if}
  {/if}

  {#if rows.length}
    <p class="provider-note muted">
      {#if providerProblem}{providerProblem}
      {:else if provider}
        {#if workspace}Provider <strong>{provider.name}</strong>
        {:else}Check coverage or sample headers on <strong>{provider.name}</strong>.{/if}
      {/if}
    </p>
    <ol class="group-list" role="list" aria-label="Direct search groups">
      {#each rows as { name, key }, index (key)}
        {@const providerGroup = checkKey(provider?.name ?? '', name)}
        {@const check = checks[providerGroup]}
        {@const sample = samples[providerGroup]}
        {@const positions = sampleSizesByGroup[providerGroup] ?? sampleSizes[0]}
        {@const archive = archives[providerGroup]}
        {@const archivePositions = archiveSizesByGroup[providerGroup] ?? archiveSizes[0]}
        {@const archiveAction = archiveActions[providerGroup]}
        {@const archiveBusy = !!busyArchiveGroup && busyArchiveGroup !== name}
        {@const archiveDataset = archiveDatasets.find((dataset) => dataset.group === name)}
        {@const canContinueOlder = !!archiveDataset?.chunkCount}
        {@const retention = workspace && retentionStatus(check?.state === 'ready' ? check.coverage : undefined, archiveDataset?.savedRanges ?? noSavedRanges)}
        <li class:group-card={workspace}>
          <div class="group-row">
            <div class="group-name">
              <span class="group-position" aria-hidden="true">{index + 1}</span>
              <strong class="mono">{name}</strong>
            </div>
            {#if workspace}
              {@const failedCount = archive?.failedRanges?.length ?? 0}
              <div class="group-chips" role="group" aria-label={`Archive status for ${name}`}>
                {#if retention && canContinueOlder}
                  <span class="chip">{runPercentage.format(retention.share)} of retention</span>
                {/if}
                {#if failedCount}
                  <span class="chip chip-warn">{articleCount.format(failedCount)} failed {failedCount === 1 ? 'range' : 'ranges'}</span>
                {/if}
                {#if archive?.state === 'running'}
                  <span class="chip chip-live">Running</span>
                {/if}
              </div>
            {:else}
              <div class="group-actions">
                {#if editable}
                  {#if rows.length > 1}
                    <button type="button" class="button-ghost icon-action" aria-disabled={index === 0} aria-label={`Move ${name} earlier`} onclick={() => moveGroup(index, index - 1)}>↑</button>
                    <button type="button" class="button-ghost icon-action" aria-disabled={index === rows.length - 1} aria-label={`Move ${name} later`} onclick={() => moveGroup(index, index + 1)}>↓</button>
                  {/if}
                  <button type="button" class="button-ghost icon-action" aria-label={`Remove ${name}`} onclick={() => onChange(groups.filter((_, position) => position !== index))}>×</button>
                {/if}
                <button
                  type="button"
                  class="button-ghost"
                  aria-label={`Check coverage for ${name}`}
                  disabled={!!providerProblem || check?.state === 'checking'}
                  onclick={() => { void checkCoverage(name) }}
                >{check?.state === 'checking' ? 'Checking…' : 'Check coverage'}</button>
              </div>
            {/if}
          </div>
          {#if workspace}
            <div class="archive-actions">
              {#if archiveAvailable}
                {#if archive?.state === 'running'}
                  <label class="run-size">
                    Fetch speed
                    <select
                      value={archiveSpeedValue(providerGroup, archive)}
                      disabled={!provider || !!providerProblem || !!archiveAction}
                      onchange={(event) => { void changeArchiveSpeed(name, event.currentTarget.value) }}
                    >
                      {#each archiveSpeeds as speed (speed)}
                        <option value={speed}>{speed === 'auto' ? 'Auto' : `${speed} ${speed === 1 ? 'worker' : 'workers'}`}</option>
                      {/each}
                    </select>
                  </label>
                  <button
                    type="button"
                    class="button-ghost"
                    aria-label={`Cancel archive for ${name}`}
                    disabled={!!archiveAction}
                    onclick={() => { void changeArchive(name, 'cancel') }}
                  >{archiveAction === 'cancel' ? 'Cancelling…' : 'Cancel'}</button>
                {:else if retention && retention.missing === 0n}
                  <strong class="archive-up-to-date">Archive up to date</strong>
                {:else if retention}
                  <button
                    type="button"
                    class="button-action"
                    disabled={!provider || !!providerProblem || !!archiveAction || !archive || !!busyArchiveGroup}
                    onclick={() => {
                      if (retention.quickCatchUp) void changeArchive(name, 'catchUp')
                      else confirmArchiveAll(name, retention.missing)
                    }}
                  >{archiveAction ? 'Starting…' : `Fetch ${articleCount.format(retention.missing)} missing positions`}</button>
                {/if}
              {/if}
              <button
                type="button"
                class="button-ghost"
                aria-label={`Refresh coverage for ${name}`}
                disabled={!!providerProblem || check?.state === 'checking'}
                onclick={() => { void checkCoverage(name) }}
              >{check?.state === 'checking' ? 'Checking…' : 'Refresh coverage'}</button>
            </div>
          {/if}
          {#if archiveAvailable}
            <section class="archive-run" class:archive-run-plain={workspace} aria-label={`Header archive for ${name}`}>
              {#if !workspace}
                <div class="archive-toolbar">
                  <strong>Archive headers</strong>
                  {#if archive?.state === 'running'}
                    <label class="run-size">
                      Fetch speed
                      <select
                        value={archiveSpeedValue(providerGroup, archive)}
                        disabled={!provider || !!providerProblem || !!archiveAction}
                        onchange={(event) => { void changeArchiveSpeed(name, event.currentTarget.value) }}
                      >
                        {#each archiveSpeeds as speed (speed)}
                          <option value={speed}>{speed === 'auto' ? 'Auto' : `${speed} ${speed === 1 ? 'worker' : 'workers'}`}</option>
                        {/each}
                      </select>
                    </label>
                    <button
                      type="button"
                      class="button-ghost"
                      aria-label={`Cancel archive for ${name}`}
                      disabled={!!archiveAction}
                      onclick={() => { void changeArchive(name, 'cancel') }}
                    >{archiveAction === 'cancel' ? 'Cancelling…' : 'Cancel'}</button>
                  {/if}
                </div>
              {/if}
              {#if !workspace && archive?.state !== 'running'}
                <div class="sample-controls">
                  <label>
                    Article positions per run
                    <select
                      value={archivePositions}
                      disabled={!provider || !!providerProblem || !!archiveAction}
                      onchange={(event) => { archiveSizesByGroup[providerGroup] = Number(event.currentTarget.value) }}
                    >
                      {#each archiveSizes as size (size)}
                        <option value={size}>{articleCount.format(size)}</option>
                      {/each}
                    </select>
                  </label>
                  <label>
                    Fetch speed
                    <select
                      value={archiveSpeedValue(providerGroup, archive)}
                      disabled={!provider || !!providerProblem || !!archiveAction}
                      onchange={(event) => { void changeArchiveSpeed(name, event.currentTarget.value) }}
                    >
                      {#each archiveSpeeds as speed (speed)}
                        <option value={speed}>{speed === 'auto' ? 'Auto' : `${speed} ${speed === 1 ? 'worker' : 'workers'}`}</option>
                      {/each}
                    </select>
                  </label>
                  <button
                    type="button"
                    class="button-action"
                    aria-label={`Archive recent for ${name}`}
                    disabled={!provider || !!providerProblem || !!archiveAction || !archive || archiveBusy}
                    onclick={() => { void changeArchive(name, 'recent', archivePositions) }}
                  >{archiveAction === 'recent' ? 'Starting…' : 'Archive recent'}</button>
                  <button
                    type="button"
                    class="button-ghost"
                    aria-label={`Continue older for ${name}`}
                    disabled={!provider || !!providerProblem || !!archiveAction || !archive || !canContinueOlder || archiveBusy}
                    onclick={() => { void changeArchive(name, 'older', archivePositions) }}
                  >{archiveAction === 'older' ? 'Starting…' : 'Continue older'}</button>
                  <button
                    type="button"
                    class="button-ghost"
                    aria-label={`Archive all for ${name}`}
                    disabled={!provider || !!providerProblem || !!archiveAction || !archive || archiveBusy}
                    onclick={() => confirmArchiveAll(name)}
                  >{archiveAction === 'all' ? 'Starting…' : 'Archive all'}</button>
                </div>
              {/if}
              {#if archiveBusy}
                <p class="muted">Wait for the archive run for <strong class="mono">{busyArchiveGroup}</strong> to finish before starting this group.</p>
              {:else if !workspace && archive?.state !== 'running' && provider && !providerProblem && !canContinueOlder}
                <p class="muted">Save a batch with Archive recent or Archive all before continuing older.</p>
              {/if}
              <div class:check-result={!!archiveAction || !!archive || !!archiveStatusErrors[providerGroup]} aria-live="polite">
                {#if archiveErrors[providerGroup]}<p class="failed"><EnvironmentText text={archiveErrors[providerGroup]} /></p>{/if}
                {#if archiveStatusErrors[providerGroup]}<p class="failed"><EnvironmentText text={archiveStatusErrors[providerGroup]} /></p>{/if}
                {#if archive && archive.state !== 'idle'}
                  {@const fetchElapsed = archive.fetchElapsedMs ?? 0}
                  {@const hasRate = fetchElapsed >= 1_000 && archive.scannedPositions > 0}
                  {@const skippedFailed = archive.skippedFailedPositions ?? 0}
                  {@const failed = archive.failedPositions ?? 0}
                  {@const processed = archive.scannedPositions + archive.reusedPositions + skippedFailed + failed}
                  {@const remaining = archive.targetPositions - processed}
                  {#if archive.state === 'running'}
                    <p>{archive.scheduled ? 'Scheduled catch-up in progress…' : archive.checkingSaved ? 'Checking saved batches…' : 'Archiving headers…'}</p>
                    {#if archivePhaseLabel(archive.phase)}<p class="muted archive-phase">{archivePhaseLabel(archive.phase)}</p>{/if}
                  {:else if archive.state === 'complete'}
                    {#if archive.targetPositions > 0}
                      {#if skippedFailed || failed}
                        <p>{archive.scheduled ? 'Scheduled catch-up finished with failed ranges.' : 'Archive run finished with failed ranges.'}</p>
                      {:else}
                        <p>{archive.scheduled ? 'Scheduled catch-up complete.' : 'Archive run complete.'}</p>
                      {/if}
                    {:else if !archive.note}
                      <p>{archive.scheduled ? 'No new positions to archive.' : 'No article positions to archive.'}</p>
                    {/if}
                  {:else if archive.state === 'cancelled'}
                    <p>Archive run cancelled. Completed batches remain available.</p>
                  {:else}
                    <p class="failed">{archive.error ?? 'The archive run failed.'}</p>
                  {/if}
                  {#if archive.note}<p>{archive.note}</p>{/if}
                  {#if archive.targetPositions > 0}
                    <progress aria-label={`Archive progress for ${name}`} value={processed} max={archive.targetPositions}></progress>
                    {@const share = Math.floor(processed / archive.targetPositions * 10000) / 10000}
                    <p>{articleCount.format(processed)} of {articleCount.format(archive.targetPositions)} positions processed ({processed > 0 && !share ? '<0.01%' : runPercentage.format(share)})</p>
                  {/if}
                  {#if archive.state === 'running' && !archiveStatusErrors[providerGroup]}
                    {@const throughput = throughputGraph(archiveSamples[providerGroup] ?? [])}
                    {#if throughput}
                      <figure class="throughput-figure">
                        <svg
                          class="throughput-graph"
                          viewBox="0 0 640 140"
                          role="img"
                          aria-label={`Archive throughput for ${name}: ${formatRatePerMinute(throughput.latest)} now, peak ${formatRatePerMinute(throughput.peak)} over ${formatElapsed(throughput.elapsed)}`}
                        >
                          {#each throughput.yTicks as tick (tick.y)}
                            <line class="throughput-grid" x1="78" x2="615" y1={tick.y} y2={tick.y}></line>
                            <text class="throughput-tick" x="72" y={tick.y + 4} text-anchor="end">{formatRatePerMinute(tick.value)}</text>
                          {/each}
                          {#each throughput.xTicks as tick (tick.at)}
                            <text class="throughput-tick" x={tick.x} y="134" text-anchor="middle">{formatElapsed(tick.at - throughput.start)}</text>
                          {/each}
                          {#each throughput.bars as bar, index (index)}
                            <rect class="throughput-bar" x={bar.x.toFixed(1)} y={bar.y.toFixed(1)} width={bar.width.toFixed(1)} height={bar.height.toFixed(1)}></rect>
                          {/each}
                        </svg>
                        <figcaption class="throughput-caption">Now {formatRatePerMinute(throughput.latest)} · peak {formatRatePerMinute(throughput.peak)} · {formatElapsed(throughput.elapsed)} elapsed</figcaption>
                      </figure>
                    {/if}
                  {/if}
                  <dl class="archive-totals">
                    <div><dt>Headers saved</dt><dd>{articleCount.format(archive.fetchedHeaders)}</dd></div>
                    <div><dt>Positions reused</dt><dd>{articleCount.format(archive.reusedPositions)}</dd></div>
                    {#if skippedFailed}<div><dt>Previously failed positions skipped</dt><dd>{articleCount.format(skippedFailed)}</dd></div>{/if}
                    {#if failed}<div><dt>Positions failed this run</dt><dd>{articleCount.format(failed)}</dd></div>{/if}
                    {#if archive.workers}<div><dt>Fetch workers</dt><dd>{articleCount.format(archive.workers)}</dd></div>{/if}
                    {#if archive.deferredCount}<div><dt>Batches deferred</dt><dd>{articleCount.format(archive.deferredCount)}</dd></div>{/if}
                    <div><dt>Bytes saved</dt><dd>{formatSampleSize(archive.storedBytes)}</dd></div>
                    <div><dt>Elapsed time</dt><dd>{formatArchiveElapsed(archive.elapsedMs)}</dd></div>
                    {#if hasRate}
                      <div><dt>Average headers/min</dt><dd>{articleCount.format(Math.round(archive.fetchedHeaders * 60_000 / fetchElapsed))}</dd></div>
                      {#if archive.state === 'running' && remaining > 0}
                        <div><dt>Estimated time left</dt><dd>{formatArchiveEstimate(remaining * fetchElapsed / archive.scannedPositions)}</dd></div>
                      {/if}
                    {/if}
                  </dl>
                  {#if archive.state === 'running' && archive.phase === 'fetching' && archive.workerStates?.length}
                    <ul class="archive-activity archive-workers" aria-label={`Fetch workers for ${name}`}>
                      {#each archive.workerStates as worker (worker.id)}
                        <li class="mono">{archiveWorkerLine(worker, archiveReceivedAt[providerGroup] ?? 0, workerNow)}</li>
                      {/each}
                    </ul>
                  {/if}
                  {#if archive.state === 'running' && archive.events?.length}
                    <ol class="archive-activity" aria-label={`Archive activity for ${name}`}>
                      {#each archive.events.slice(-7) as event, index (`${event.at}-${index}`)}
                        <li class="mono">{archiveEventLine(event)}</li>
                      {/each}
                    </ol>
                  {/if}
                {:else if !archive && !archiveStatusErrors[providerGroup] && provider && !providerProblem}
                  <p class="muted">Checking archive status…</p>
                {/if}
              </div>
              {#if archive?.failedRanges?.length}
                {#if workspace}
                  {@const ranges = archive.failedRanges}
                  {@const firstFailed = ranges.reduce((low, range) => range.first < low ? range.first : low, ranges[0].first)}
                  {@const lastFailed = ranges.reduce((high, range) => range.last > high ? range.last : high, ranges[0].last)}
                  {@const lastFailedError = [...ranges].reverse().find((range) => range.lastError)?.lastError}
                  <div class="failed-strip">
                    <p class="failed-strip-count">
                      {ranges.length === 1 ? 'One range failed to archive and will be skipped by regular runs.' : `${articleCount.format(ranges.length)} ranges failed to archive and will be skipped by regular runs.`}
                    </p>
                    <p class="muted">
                      Positions {articleCount.format(firstFailed)}–{articleCount.format(lastFailed)}
                      {#if lastFailedError} · last error: <EnvironmentText text={lastFailedError} />{/if}
                    </p>
                    {#if ranges.length > 4}
                      <details class="failed-strip-details">
                        <summary>Show all {articleCount.format(ranges.length)} failed ranges</summary>
                        <ul>
                          {#each ranges as range (JSON.stringify([range.first, range.last]))}
                            <li>
                              <code>{articleCount.format(range.first)}–{articleCount.format(range.last)}</code>
                              {#if range.lastError}<span class="muted"> — <EnvironmentText text={range.lastError} /></span>{/if}
                            </li>
                          {/each}
                        </ul>
                      </details>
                    {:else}
                      <ul>
                        {#each ranges as range (JSON.stringify([range.first, range.last]))}
                          <li>
                            <code>{articleCount.format(range.first)}–{articleCount.format(range.last)}</code>
                            {#if range.lastError}<span class="muted"> — <EnvironmentText text={range.lastError} /></span>{/if}
                          </li>
                        {/each}
                      </ul>
                    {/if}
                    <button
                      type="button"
                      class="button-ghost"
                      aria-label={`Retry failed ranges for ${name}`}
                      disabled={!!archiveAction || archive.state === 'running' || archiveBusy}
                      onclick={() => { void changeArchive(name, 'retryFailed') }}
                    >{archiveAction === 'retryFailed' ? 'Starting…' : 'Retry failed ranges'}</button>
                  </div>
                {:else}
                  <div class="failed-ranges">
                    <p class="failed">{archive.failedRanges.length === 1 ? 'One range failed to archive and will be skipped by regular runs:' : `${articleCount.format(archive.failedRanges.length)} ranges failed to archive and will be skipped by regular runs:`}</p>
                    <ul>
                      {#each archive.failedRanges as range (JSON.stringify([range.first, range.last]))}
                        <li>
                          <code>{articleCount.format(range.first)}–{articleCount.format(range.last)}</code>
                          {#if range.lastError}<span class="muted"> — <EnvironmentText text={range.lastError} /></span>{/if}
                        </li>
                      {/each}
                    </ul>
                    <button
                      type="button"
                      class="button-ghost"
                      aria-label={`Retry failed ranges for ${name}`}
                      disabled={!!archiveAction || archive.state === 'running' || archiveBusy}
                      onclick={() => { void changeArchive(name, 'retryFailed') }}
                    >{archiveAction === 'retryFailed' ? 'Starting…' : 'Retry failed ranges'}</button>
                  </div>
                {/if}
              {/if}
            </section>
          {/if}
          {#if workspace && provider && (archiveAvailable || indexAvailable)}
            {@const indexStatus = indexStatuses[providerGroup]}
            {@const savedBatches = archiveAvailable ? archiveDataset?.chunkCount ?? 0 : undefined}
            {@const pendingBatches = savedBatches !== undefined && indexStatus && indexStatus.state !== 'failed' && indexStatus.indexedBatches <= savedBatches
              ? savedBatches - indexStatus.indexedBatches : undefined}
            {@const samples = archiveSamples[providerGroup]}
            {@const liveArchive = archiveAvailable && !providerProblem && !archiveStatusErrors[providerGroup] ? archive : undefined}
            {@const rate = liveArchive?.state === 'running' ? sampleRate(samples?.at(-2), samples?.at(-1)) : undefined}
            <dl class="archive-stats" aria-label={`Archive and index statistics for ${name}`}>
              <div><dt>Saved positions</dt><dd>{archiveAvailable ? articleCount.format(archiveDataset?.coveredPositions ?? 0) : 'Unavailable'}</dd></div>
              <div><dt>Saved batches</dt><dd>{savedBatches === undefined ? 'Unavailable' : articleCount.format(savedBatches)}</dd></div>
              <div><dt>Indexed headers</dt><dd>{indexStatus ? articleCount.format(indexStatus.indexedHeaders) : 'Unavailable'}</dd></div>
              <div><dt>Indexed batches</dt><dd>{indexStatus ? articleCount.format(indexStatus.indexedBatches) : 'Unavailable'}</dd></div>
              <div><dt>Estimated pending batches</dt><dd>{pendingBatches === undefined ? 'Unavailable' : articleCount.format(pendingBatches)}</dd></div>
              <div><dt>SQLite database (all groups)</dt><dd>{indexStatus ? formatSampleSize(indexStatus.databaseBytes) : 'Unavailable'}</dd></div>
              <div><dt>Current archive speed</dt><dd>{rate !== undefined ? articleCount.format(Math.round(rate)) + ' headers/min' : liveArchive?.state === 'running' ? 'Measuring…' : liveArchive ? 'Idle' : 'Unavailable'}</dd></div>
            </dl>
          {/if}
          {#if check}
            <div class="check-result" aria-live="polite">
              {#if check.state === 'checking'}
                <p class="muted">Checking article coverage…</p>
              {:else if check.state === 'failed'}
                <p class="failed"><EnvironmentText text={check.message} /></p>
              {:else}
                {@const { estimatedArticles, oldestObservedAt, newestObservedAt, sampleIncomplete } = check.coverage}
                <dl>
                  <div><dt>Estimated articles</dt><dd>{articleCount.format(estimatedArticles)}</dd></div>
                  {#if estimatedArticles > 0 && (oldestObservedAt || newestObservedAt)}
                    <div>
                      <dt>Oldest observed</dt>
                      <dd>{#if oldestObservedAt}<time datetime={oldestObservedAt}>{oldestObservedAt.slice(0, 10)}</time>{:else}Unavailable{/if}</dd>
                    </div>
                    <div>
                      <dt>Newest observed</dt>
                      <dd>{#if newestObservedAt}<time datetime={newestObservedAt}>{newestObservedAt.slice(0, 10)}</time>{:else}Unavailable{/if}</dd>
                    </div>
                  {/if}
                </dl>
                {#if estimatedArticles === 0}<p class="muted">No articles reported.</p>
                {:else if sampleIncomplete}<p class="incomplete">Date sampling was interrupted. Check the server logs for details.</p>
                {:else if !oldestObservedAt && !newestObservedAt}<p class="muted">No dated headers were observed in the sample.</p>{/if}
              {/if}
            </div>
          {/if}
          {#if archiveAvailable && provider && !providerProblem}
            <ArchiveCoverage
              coverage={check?.state === 'ready' ? check.coverage : undefined}
              savedRanges={archiveDataset?.savedRanges ?? noSavedRanges}
              failedRanges={archive?.failedRanges ?? noFailedRanges}
              checking={!check || check.state === 'checking'}
            />
            <CoverageGrid
              coverage={check?.state === 'ready' ? check.coverage : undefined}
              savedRanges={archiveDataset?.savedRanges ?? noSavedRanges}
              failedRanges={archive?.failedRanges ?? noFailedRanges}
              activeRanges={archive?.state === 'running' ? archive.activeRanges : undefined}
            />
          {/if}
          {#if workspace && archiveAvailable && provider && !providerProblem && canContinueOlder}
            <ArchiveTimeline
              provider={provider.name}
              group={name}
              oldestObservedAt={check?.state === 'ready' ? check.coverage.oldestObservedAt : undefined}
              newestObservedAt={check?.state === 'ready' ? check.coverage.newestObservedAt : undefined}
              refreshToken={timelineRefreshes[providerGroup]}
            />
          {/if}
          {#if workspace}
            <details class="header-sample archive-tools">
              <summary aria-label={`Archive tools for ${name}`}>Archive tools</summary>
              {#if archiveAvailable && archive?.state !== 'running'}
                <div class="sample-section">
                  <strong>Manual archive</strong>
                  <div class="archive-actions">
                        <label class="run-size">
                          Article positions per run
                          <select
                            value={archivePositions}
                            disabled={!provider || !!providerProblem || !!archiveAction}
                            onchange={(event) => { archiveSizesByGroup[providerGroup] = Number(event.currentTarget.value) }}
                          >
                            {#each archiveSizes as size (size)}
                              <option value={size}>{articleCount.format(size)}</option>
                            {/each}
                          </select>
                        </label>
                        <label class="run-size">
                          Fetch speed
                          <select
                            value={archiveSpeedValue(providerGroup, archive)}
                            disabled={!provider || !!providerProblem || !!archiveAction}
                            onchange={(event) => { void changeArchiveSpeed(name, event.currentTarget.value) }}
                          >
                            {#each archiveSpeeds as speed (speed)}
                              <option value={speed}>{speed === 'auto' ? 'Auto' : `${speed} ${speed === 1 ? 'worker' : 'workers'}`}</option>
                            {/each}
                          </select>
                        </label>
                        <button
                          type="button"
                          class="button-ghost"
                          aria-label={`Archive recent for ${name}`}
                          disabled={!provider || !!providerProblem || !!archiveAction || !archive || !!busyArchiveGroup}
                          onclick={() => { void changeArchive(name, 'recent', archivePositions) }}
                        >{archiveAction === 'recent' ? 'Starting…' : 'Archive recent'}</button>
                        <button
                          type="button"
                          class="button-ghost"
                          aria-label={`Continue older for ${name}`}
                          disabled={!provider || !!providerProblem || !!archiveAction || !archive || !canContinueOlder || !!busyArchiveGroup}
                          onclick={() => { void changeArchive(name, 'older', archivePositions) }}
                        >{archiveAction === 'older' ? 'Starting…' : 'Continue older'}</button>
                        <button
                          type="button"
                          class="button-ghost"
                          aria-label={`Archive all for ${name}`}
                          disabled={!provider || !!providerProblem || !!archiveAction || !archive || !!busyArchiveGroup}
                          onclick={() => confirmArchiveAll(name)}
                        >{archiveAction === 'all' ? 'Starting…' : 'Archive all'}</button>
                  </div>
                </div>
              {/if}
              <div class="sample-section">
                <strong>Sample headers</strong>
                {@render sampleControls(name, providerGroup, sample, positions)}
              </div>
              {#if indexAvailable && provider}
                <ArchiveIndex provider={provider.name} group={name} automatic={autoIndex}
                  onStatusChange={(status) => { indexStatuses[providerGroup] = status }} />
              {/if}
            </details>
          {:else}
            <details class="header-sample">
              <summary aria-label={`Sample headers for ${name}`}>Sample headers</summary>
              {@render sampleControls(name, providerGroup, sample, positions)}
            </details>
          {/if}
        </li>
      {/each}
    </ol>
  {:else}
    <p class="provider-note muted">Choose a newsgroup each time you run Direct search.</p>
  {/if}
</div>

{#if archiveAvailable}
  <dialog
    class="archive-all-dialog"
    bind:this={archiveAllDialog}
    aria-labelledby={`${id}-archive-all-heading`}
    aria-describedby={`${id}-archive-all-description`}
  >
    <h2 id={`${id}-archive-all-heading`}>Archive all retained headers</h2>
    <p id={`${id}-archive-all-description`}>
      {#if archiveAllMissing !== undefined}<strong>{articleCount.format(archiveAllMissing)} positions are missing.</strong>{' '}{/if}
      Archive headers from the oldest available position to the newest for <strong>{archiveAllGroup}</strong>. This can take hours and use significant storage. You can cancel and rerun to reuse saved batches.</p>
    <form class="archive-all-actions" onsubmit={startArchiveAll}>
      <button type="button" class="button-ghost" onclick={() => archiveAllDialog?.close()}>Cancel</button>
      <button type="submit" disabled={!!busyArchiveGroup}>Start full archive</button>
    </form>
  </dialog>
{/if}

<style>
  .archive-all-dialog {
    inline-size: min(28rem, calc(100% - 2rem));
    padding: 1.25rem;
    border: 1px solid var(--line);
    border-radius: var(--panel-radius);
    background: var(--petrol-raised);
    color: var(--bone);
    box-shadow: 0 12px 32px var(--drawer-shadow);
    overflow-wrap: anywhere;
  }
  .archive-all-dialog::backdrop { background: var(--overlay); }
  .archive-all-actions { display: flex; justify-content: flex-end; flex-wrap: wrap; gap: .5rem; }
  .group-editor { min-inline-size: 0; }
  .entry { display: flex; flex-wrap: wrap; gap: .5rem; }
  .entry input { flex: 1 1 9rem; min-inline-size: 0; }
  .provider-note, .group-editor > .failed { margin: .5rem 0; font-size: var(--t-small); }
  .group-list { list-style: none; display: grid; gap: .375rem; padding: 0; margin: 0; }
  .group-list li { min-inline-size: 0; padding: .5rem .625rem; border: 1px solid var(--line); border-radius: .5rem; background: var(--surface-subtle); }
  .group-row { display: flex; align-items: center; flex-wrap: wrap; gap: .375rem .75rem; justify-content: space-between; }
  .archive-workspace .group-list > li { background: light-dark(var(--petrol-raised), var(--surface-subtle)); }
  .archive-workspace .group-row {
    padding: .375rem .5rem;
    border-radius: .375rem;
    background: light-dark(var(--surface-subtle), transparent);
  }
  .group-name, .group-actions { display: flex; align-items: center; gap: .375rem; }
  .group-name { min-inline-size: 0; overflow-wrap: anywhere; font-size: var(--t-small); }
  .group-position { flex: none; color: var(--lichen); padding-inline-end: .25rem; font-variant-numeric: tabular-nums; }
  .group-actions { flex-wrap: wrap; }
  .group-actions button { padding-inline: .5rem; font-size: var(--t-small); }
  .group-actions .icon-action { min-inline-size: 2.125rem; padding-inline: .375rem; font-size: 1rem; }
  .icon-action[aria-disabled='true'] { opacity: .45; cursor: default; }
  .check-result { margin-block-start: .5rem; padding-block-start: .5rem; border-block-start: 1px solid var(--line); font-size: var(--t-small); }
  .check-result p { margin: 0; overflow-wrap: anywhere; }
  .check-result dl { display: flex; flex-wrap: wrap; gap: .375rem 1rem; margin: 0; }
  .check-result dl + p { margin-block-start: .25rem; }
  .check-result dt { color: var(--lichen); }
  .check-result dd { margin: 0; font-weight: 600; }
  .header-sample { margin-block-start: .5rem; padding-block-start: .5rem; border-block-start: 1px solid var(--line); font-size: var(--t-small); }
  .header-sample summary { inline-size: fit-content; cursor: pointer; font-weight: 600; }
  .archive-run { margin-block-start: .75rem; padding: .625rem; border: 1px solid var(--line); border-radius: .5rem; background: var(--surface-subtle); font-size: var(--t-small); }
  .archive-toolbar { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: .375rem; }
  .archive-toolbar button { font-size: inherit; }
  .archive-run > p, .header-sample > p, .sample-section > p { margin: .375rem 0; }
  .archive-run .sample-controls { padding-block: .25rem; }
  .failed-ranges { margin-block-start: .5rem; font-size: inherit; }
  .failed-ranges p { margin: .375rem 0; }
  .failed-ranges ul { margin: .25rem 0 .5rem; padding-inline-start: 1.25rem; }
  .failed-ranges li { margin-block: .125rem; overflow-wrap: anywhere; }
  .archive-tools .sample-section { margin-block-start: .625rem; }
  .sample-controls { display: flex; align-items: end; flex-wrap: wrap; gap: .5rem; }
  .sample-controls label { display: grid; gap: .25rem; font-size: inherit; }
  .sample-controls button { font-size: inherit; }
  .check-result progress { display: block; inline-size: 100%; margin-block: .375rem; accent-color: var(--timeline); }
  .archive-stats {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(6rem, 100%), 1fr));
    gap: .5rem .875rem;
    margin: .625rem 0 0;
    padding: .625rem .75rem;
    border: 1px solid var(--line);
    border-radius: .5rem;
    background: var(--surface-subtle);
    font-size: var(--t-small);
  }
  .archive-stats dt { color: var(--lichen); }
  .archive-stats dd { margin: 0; font-weight: 650; font-variant-numeric: tabular-nums; }
  .throughput-figure { margin: .25rem 0 .5rem; }
  .throughput-graph { display: block; inline-size: 100%; block-size: auto; }
  .throughput-graph .throughput-grid { stroke: var(--line); stroke-width: 1; }
  .throughput-graph .throughput-tick { fill: var(--lichen); font-size: 11px; font-family: inherit; }
  .throughput-graph .throughput-bar { fill: var(--timeline); opacity: .8; }
  .throughput-caption { margin: .125rem 0 0; color: var(--lichen); font-size: var(--t-small); font-variant-numeric: tabular-nums; }
  .archive-activity {
    margin: .25rem 0 .5rem;
    padding: .375rem .5rem;
    border: 1px solid var(--line);
    border-radius: .375rem;
    background: var(--petrol-raised);
    list-style: none;
    font-size: var(--t-small);
  }
  .archive-phase { margin-block-start: .125rem; color: var(--lichen); }
  .archive-activity li {
    margin: .0625rem 0;
    color: var(--lichen);
    font-variant-numeric: tabular-nums;
    overflow-wrap: anywhere;
  }
  .check-result .archive-totals { margin-block-start: .375rem; }
  .incomplete { color: var(--sodium-text); }
  .failed { color: var(--signal-text); }

  .group-card {
    display: grid;
    gap: .375rem;
    padding: .625rem .75rem;
    border-color: var(--control-line);
    background: light-dark(var(--petrol-raised), var(--surface-subtle));
  }
  .group-card .group-row { padding: 0; background: transparent; }
  .group-card .group-name strong { color: var(--timeline); }
  .group-chips {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: .25rem .375rem;
    margin-inline-start: auto;
  }
  .chip {
    padding: .1rem .5rem;
    border: 1px solid var(--line);
    border-radius: 999px;
    background: var(--petrol-raised);
    color: var(--lichen);
    font-size: var(--t-small);
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .chip-warn {
    border-color: var(--sodium);
    background: var(--sodium-wash);
    color: var(--sodium-text);
    font-weight: 650;
  }
  .chip-live {
    border-color: var(--timeline);
    color: var(--timeline);
    font-weight: 650;
  }
  .archive-actions {
    display: flex;
    align-items: end;
    flex-wrap: wrap;
    gap: .5rem;
  }
  .archive-actions .run-size {
    display: grid;
    gap: .25rem;
    font-size: var(--t-small);
  }
  .archive-up-to-date { align-self: center; color: var(--verdigris); }
  .archive-actions button { font-size: var(--t-small); }
  .archive-run-plain {
    margin-block-start: .25rem;
    padding: 0;
    border: 0;
    background: transparent;
  }
  .failed-strip {
    margin-block-start: .5rem;
    padding: .625rem .75rem;
    border: 1px solid var(--sodium);
    border-radius: .5rem;
    background: var(--sodium-wash);
    font-size: var(--t-small);
  }
  .failed-strip-count { margin: 0; color: var(--sodium-text); font-weight: 650; }
  .failed-strip > p { margin: .125rem 0; overflow-wrap: anywhere; }
  .failed-strip ul { margin: .375rem 0 .5rem; padding-inline-start: 1.25rem; }
  .failed-strip li { margin-block: .125rem; overflow-wrap: anywhere; }
  .failed-strip-details summary { cursor: pointer; font-weight: 600; }
</style>
