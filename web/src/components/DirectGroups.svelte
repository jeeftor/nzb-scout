<script lang="ts">
  import { HTTPError, post } from '../lib/api'
  import type { components } from '../lib/schema'

  type Provider = components['schemas']['ProviderInfo']
  type Coverage = components['schemas']['GroupCoverage']
  type HeaderSample = components['schemas']['GroupHeaderSample']
  type Check = { state: 'checking' } | { state: 'ready'; coverage: Coverage } | { state: 'failed'; message: string }
  type Sample = { state: 'sampling' } | { state: 'ready'; result: HeaderSample } | { state: 'failed'; message: string }

  let {
    id, groups, editable, entry = $bindable(), provider, providerProblem, onChange,
  }: {
    id: string
    groups: string[]
    editable: boolean
    entry: string
    provider: Provider | undefined
    providerProblem: string
    onChange: (groups: string[]) => void
  } = $props()

  const maxGroups = 32
  const groupName = /^[A-Za-z0-9_+-]+(?:\.[A-Za-z0-9_+-]+)*$/
  const articleCount = new Intl.NumberFormat()
  const measurement = new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 })
  const sampleSizes = [1000, 5000, 10000]
  let checks = $state<Record<string, Check>>({})
  let samples = $state<Record<string, Sample>>({})
  let sampleSizesByGroup = $state<Record<string, number>>({})
  let inputError = $state('')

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

  async function checkCoverage(group: string) {
    if (!provider || providerProblem) return
    const name = provider.name
    const key = checkKey(name, group)
    checks[key] = { state: 'checking' }
    try {
      const coverage = await post<Coverage>(`/api/v1/providers/${encodeURIComponent(name)}/groups/coverage`, { group })
      checks[key] = { state: 'ready', coverage }
    } catch (error) {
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

<div class="group-editor">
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
      {:else if provider}Check coverage or sample headers on <strong>{provider.name}</strong>.
      {/if}
    </p>
    <ol class="group-list" role="list" aria-label="Direct search groups">
      {#each rows as { name, key }, index (key)}
        {@const providerGroup = checkKey(provider?.name ?? '', name)}
        {@const check = checks[providerGroup]}
        {@const sample = samples[providerGroup]}
        {@const positions = sampleSizesByGroup[providerGroup] ?? sampleSizes[0]}
        <li>
          <div class="group-row">
            <div class="group-name">
              <span class="group-position" aria-hidden="true">{index + 1}</span>
              <strong class="mono">{name}</strong>
            </div>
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
          </div>
          {#if check}
            <div class="check-result" aria-live="polite">
              {#if check.state === 'checking'}
                <p class="muted">Checking article coverage…</p>
              {:else if check.state === 'failed'}
                <p class="failed">{check.message}</p>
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
          <details class="header-sample">
            <summary aria-label={`Sample headers for ${name}`}>Sample headers</summary>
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
                <p class="failed">{sample.message}</p>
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
          </details>
        </li>
      {/each}
    </ol>
  {:else}
    <p class="provider-note muted">Choose a newsgroup each time you run Direct search.</p>
  {/if}
</div>

<style>
  .group-editor { min-inline-size: 0; }
  .entry { display: flex; flex-wrap: wrap; gap: .5rem; }
  .entry input { flex: 1 1 9rem; min-inline-size: 0; }
  .provider-note, .group-editor > .failed { margin: .5rem 0; font-size: var(--t-small); }
  .group-list { list-style: none; display: grid; gap: .375rem; padding: 0; margin: 0; }
  .group-list li { min-inline-size: 0; padding: .5rem .625rem; border: 1px solid var(--line); border-radius: .5rem; background: var(--surface-subtle); }
  .group-row { display: flex; align-items: center; flex-wrap: wrap; gap: .375rem .75rem; justify-content: space-between; }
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
  .header-sample > p { margin: .375rem 0; }
  .sample-controls { display: flex; align-items: end; flex-wrap: wrap; gap: .5rem; }
  .sample-controls label { display: grid; gap: .25rem; font-size: inherit; }
  .sample-controls button { font-size: inherit; }
  .incomplete { color: var(--sodium-text); }
  .failed { color: var(--signal-text); }
</style>
