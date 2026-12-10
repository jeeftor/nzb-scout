<script lang="ts">
  import { failedRangePositions } from '../lib/archive-position'
  import type { components } from '../lib/schema'

  type Coverage = components['schemas']['GroupCoverage']
  type SavedRange = components['schemas']['HeaderArchiveInventory']['datasets'][number]['savedRanges'][number]
  type FailedRange = components['schemas']['ArchiveFailedRange']
  type FetchRange = components['schemas']['ArchiveFetchRange']

  let { coverage, savedRanges, failedRanges = [], activeRanges }: {
    coverage?: Coverage
    savedRanges: SavedRange[]
    failedRanges?: FailedRange[]
    activeRanges?: FetchRange[]
  } = $props()

  const number = new Intl.NumberFormat()
  const percentage = new Intl.NumberFormat(undefined, { style: 'percent', maximumFractionDigits: 1 })
  const cellTarget = 12000

  type CellState = 'empty' | 'saved' | 'failed'
  type Cell = { first: bigint; last: bigint; saved: number; failed: number; state: CellState; fetching: boolean; error?: string }

  let open = $state(false)
  let grid = $state<HTMLElement>()
  let active = $state(-1)

  type Span = { first: bigint; last: bigint; lastError?: string }

  function clipRanges(ranges: Span[], first: bigint, last: bigint): Span[] {
    const clipped: Span[] = []
    for (const range of ranges) {
      if (range.last < first || range.first > last) continue
      clipped.push({
        ...range,
        first: range.first < first ? first : range.first,
        last: range.last > last ? last : range.last,
      })
    }
    return clipped
  }

  // Sweep each clipped range into the uniform buckets it overlaps so the
  // per-cell work stays proportional to coverage, not cells × ranges.
  function bucketCover(
    ranges: Span[],
    first: bigint,
    bucket: bigint,
    count: number,
  ) {
    const cover = new Array<bigint>(count).fill(0n)
    const errors: (string | undefined)[] = new Array(count)
    for (const range of ranges) {
      let cursor = range.first
      while (cursor <= range.last) {
        const index = Number((cursor - first) / bucket)
        if (index >= count) break
        const bucketEnd = first + BigInt(index + 1) * bucket - 1n
        const stop = bucketEnd < range.last ? bucketEnd : range.last
        cover[index] += stop - cursor + 1n
        if (range.lastError) errors[index] = range.lastError
        cursor = stop + 1n
      }
    }
    return { cover, errors }
  }

  const retention = $derived.by(() => {
    if (!coverage?.firstArticle || !coverage.lastArticle) return
    const first = BigInt(coverage.firstArticle)
    const last = BigInt(coverage.lastArticle)
    if (last >= first) return { first, last }
  })

  const cells = $derived.by((): Cell[] | undefined => {
    if (!open || !retention) return
    const { first, last } = retention
    const total = last - first + 1n
    const bucket = (total + BigInt(cellTarget) - 1n) / BigInt(cellTarget)
    const count = Math.min(cellTarget, Number((total + bucket - 1n) / bucket))
    if (!count) return

    const saved = clipRanges(
      savedRanges.map((range) => ({ first: BigInt(range.first), last: BigInt(range.last) })),
      first, last,
    )
    const failed = clipRanges(
      failedRanges.map((range) => ({ ...failedRangePositions(range), lastError: range.lastError })),
      first, last,
    )

    const savedCover = bucketCover(saved, first, bucket, count)
    const failedCover = bucketCover(failed, first, bucket, count)

    // The active fetch ranges overlay cell state rather than replacing it:
    // saved or failed coverage keeps its color underneath the fetching mark.
    const fetching = (activeRanges ?? []).map((range) => ({ first: BigInt(range.first), last: BigInt(range.last) }))

    const result: Cell[] = []
    for (let index = 0; index < count; index++) {
      const cellFirst = first + BigInt(index) * bucket
      const cellLast = cellFirst + bucket - 1n > last ? last : cellFirst + bucket - 1n
      const size = cellLast - cellFirst + 1n
      const savedShare = Math.min(1, Number(savedCover.cover[index]) / Number(size))
      const failedShare = Math.min(1, Number(failedCover.cover[index]) / Number(size))
      // Failed ranges win where they overlap saved coverage.
      const state: CellState = failedCover.cover[index] > 0n ? 'failed' : savedCover.cover[index] > 0n ? 'saved' : 'empty'
      result.push({
        first: cellFirst,
        last: cellLast,
        saved: savedShare,
        failed: failedShare,
        state,
        fetching: fetching.some((range) => cellLast >= range.first && cellFirst <= range.last),
        error: failedCover.errors[index],
      })
    }
    return result
  })

  function columnCount() {
    if (!grid) return 1
    return getComputedStyle(grid).gridTemplateColumns.trim().split(/\s+/).length
  }

  function onOver(event: MouseEvent) {
    const index = Number((event.target as HTMLElement).dataset?.cell)
    if (Number.isInteger(index) && index >= 0 && index < (cells?.length ?? 0)) active = index
  }

  function onFocus() {
    if (active < 0 && cells?.length) active = Math.floor(cells.length / 2)
  }

  function onKeydown(event: KeyboardEvent) {
    if (!cells?.length) return
    const last = cells.length - 1
    let next = active
    if (event.key === 'ArrowRight') next = active < 0 ? 0 : Math.min(last, active + 1)
    else if (event.key === 'ArrowLeft') next = active < 0 ? last : Math.max(0, active - 1)
    else if (event.key === 'ArrowDown') next = active < 0 ? 0 : Math.min(last, active + columnCount())
    else if (event.key === 'ArrowUp') next = active < 0 ? last : Math.max(0, active - columnCount())
    else return
    event.preventDefault()
    active = next
  }

  const detail = $derived.by(() => {
    const cell = active >= 0 ? cells?.[active] : undefined
    if (!cell) return 'Hover or use the arrow keys to inspect a position bucket.'
    const parts = [`Positions ${number.format(cell.first)}–${number.format(cell.last)}`]
    if (cell.state === 'failed') {
      parts.push(`Failed · ${cell.failed < 0.001 ? '<0.1%' : percentage.format(cell.failed)} of bucket failed`)
      if (cell.error) parts.push(`last error: ${cell.error}`)
    } else if (cell.state === 'saved') {
      parts.push(`Saved · ${cell.saved < 0.001 ? '<0.1%' : percentage.format(cell.saved)} of bucket saved`)
    } else {
      parts.push('Not yet archived')
    }
    if (cell.fetching) {
      // Name the in-flight chunk covering this bucket so a silent retry loop
      // shows its attempt count and last transient error.
      const range = activeRanges?.find((entry) => BigInt(entry.last) >= cell.first && BigInt(entry.first) <= cell.last)
      const attempt = range?.attempt ?? 1
      parts.push('Archive run fetching now')
      if (range?.worker) parts.push(`worker ${range.worker}`)
      if (attempt > 1) parts.push(`attempt ${attempt}`)
      if (range?.lastError) parts.push(`last error: ${range.lastError}`)
    }
    return parts.join(' · ')
  })
</script>

{#if retention}
  <section class="coverage-grid-section" aria-label="Article position coverage grid">
    <details bind:open>
      <summary>Coverage grid</summary>
      {#if cells?.length}
        <p class="grid-copy muted">One cell per uniform bucket across the provider’s retained range. Failed cells use the warning accent. A pulsing outline marks the ranges an archive run is fetching.</p>
        <!-- svelte-ignore a11y_no_noninteractive_tabindex (Keyboard users need arrow keys to inspect cells.) -->
        <!-- svelte-ignore a11y_no_noninteractive_element_interactions (The group is keyboard-navigable via arrow keys.) -->
        <div
          class="coverage-grid"
          bind:this={grid}
          tabindex="0"
          role="group"
          aria-label="Article position coverage by bucket. Use arrow keys to inspect cells."
          onmouseover={onOver}
          onclick={onOver}
          onfocus={onFocus}
          onkeydown={onKeydown}
        >
          {#each cells as cell, index (index)}
            <span
              class="cell"
              class:cell-saved={cell.state === 'saved'}
              class:cell-failed={cell.state === 'failed'}
              class:cell-active={index === active}
              class:cell-fetching={cell.fetching}
              data-cell={index}
              style:--share={cell.state === 'failed' ? cell.failed : cell.saved}
              aria-hidden="true"
            ></span>
          {/each}
        </div>
        <p class="grid-detail muted" aria-live="polite">{detail}</p>
      {/if}
    </details>
  </section>
{/if}

<style>
  .coverage-grid-section {
    min-inline-size: 0;
    margin-block-start: .75rem;
    padding-block-start: .75rem;
    border-block-start: 1px solid var(--line);
    font-size: var(--t-small);
  }

  summary {
    min-block-size: 2rem;
    align-content: center;
    cursor: pointer;
    font-weight: 650;
  }

  .grid-copy { margin: .375rem 0; }

  .coverage-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(4px, 1fr));
    gap: 1px;
    padding: .375rem;
    border: 1px solid var(--line);
    border-radius: .5rem;
    background: var(--petrol-raised);
  }

  .cell {
    display: block;
    block-size: 4px;
    background: var(--surface-subtle);
  }

  .cell-saved {
    background: var(--timeline);
    opacity: calc(.2 + .8 * var(--share));
  }

  .cell-failed {
    background: var(--sodium);
    opacity: calc(.35 + .65 * var(--share));
  }

  .cell-active {
    outline: 1px solid var(--bone);
    outline-offset: 0;
  }

  /* The fetching mark overlays the cell's saved/failed color instead of
     replacing it, so coverage state stays visible while a run is in flight. */
  .cell-fetching {
    outline: 1px solid var(--timeline);
    outline-offset: 0;
    animation: fetching-pulse 1.4s ease-in-out infinite;
  }

  @keyframes fetching-pulse {
    50% { filter: brightness(1.7); }
  }

  @media (prefers-reduced-motion: reduce) {
    .cell-fetching { animation: none; }
  }

  .grid-detail { margin: .375rem 0 0; overflow-wrap: anywhere; }
</style>
