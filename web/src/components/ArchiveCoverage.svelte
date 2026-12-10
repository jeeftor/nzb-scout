<script lang="ts">
  import { failedRangePositions } from '../lib/archive-position'
  import type { components } from '../lib/schema'

  type Coverage = components['schemas']['GroupCoverage']
  type SavedRange = components['schemas']['HeaderArchiveInventory']['datasets'][number]['savedRanges'][number]
  type FailedRange = components['schemas']['ArchiveFailedRange']

  let { coverage, savedRanges, failedRanges = [], checking }: {
    coverage?: Coverage
    savedRanges: SavedRange[]
    failedRanges?: FailedRange[]
    checking: boolean
  } = $props()

  const number = new Intl.NumberFormat()
  const percentage = new Intl.NumberFormat(undefined, { style: 'percent', maximumFractionDigits: 2 })
  let bar = $state<HTMLCanvasElement>()
  let probe = $state<HTMLElement>()

  const retained = $derived.by(() => {
    if (!coverage?.firstArticle || !coverage.lastArticle) return
    const first = BigInt(coverage.firstArticle)
    const last = BigInt(coverage.lastArticle)
    if (last < first) return
    const total = last - first + 1n
    let saved = 0n
    let gaps = 0
    let next = first
    const spans = []
    for (const range of savedRanges) {
      const start = BigInt(range.first)
      const end = BigInt(range.last)
      if (end < first) continue
      if (start > last) break
      const clippedStart = start < first ? first : start
      const clippedEnd = end > last ? last : end
      if (next < clippedStart) gaps++
      next = clippedEnd + 1n
      saved += clippedEnd - clippedStart + 1n
      spans.push([clippedStart - first, next - first])
    }
    if (next <= last) gaps++
    return { total, saved, gaps, spans }
  })

  // Failed ranges share the saved-range coordinate space, so they can be
  // drawn as inset warning segments at their true position spans.
  const failedMarks = $derived.by(() => {
    if (!coverage?.firstArticle || !coverage.lastArticle || !failedRanges.length) return
    const first = BigInt(coverage.firstArticle)
    const last = BigInt(coverage.lastArticle)
    if (last < first) return
    const total = last - first + 1n
    const marks: [number, number][] = []
    for (const range of failedRanges) {
      const { first: start, last: end } = failedRangePositions(range)
      if (end < first || start > last) continue
      const clippedStart = start < first ? first : start
      const clippedEnd = end > last ? last : end
      marks.push([Number(clippedStart - first), Number(clippedEnd - first) + 1])
    }
    return { total: Number(total), marks }
  })

  $effect(() => {
    const target = bar
    const data = retained
    const marks = failedMarks
    const swatch = probe
    const context = target?.getContext('2d')
    if (!target || !data || !context) return
    const draw = () => {
      context.clearRect(0, 0, target.width, target.height)
      context.fillStyle = getComputedStyle(target).color
      const scale = target.width / Number(data.total)
      for (const [start, end] of data.spans) {
        const left = Number(data.total - end) * scale
        const width = Number(end - start) * scale
        const visibleWidth = Math.max(width, 2)
        const visibleLeft = Math.max(0, Math.min(left - (visibleWidth - width) / 2, target.width - visibleWidth))
        context.fillRect(visibleLeft, 0, visibleWidth, target.height)
      }
      if (marks?.marks.length && swatch) {
        // The warning accent resolves through a probe element because
        // light-dark() custom properties are not valid canvas colors.
        context.fillStyle = getComputedStyle(swatch).color
        const markScale = target.width / Number(marks.total)
        for (const [start, end] of marks.marks) {
          const left = Number(marks.total - end) * markScale
          const width = Number(end - start) * markScale
          const visibleWidth = Math.max(width, 2)
          const visibleLeft = Math.max(0, Math.min(left - (visibleWidth - width) / 2, target.width - visibleWidth))
          context.fillRect(visibleLeft, 3, visibleWidth, target.height - 6)
        }
      }
    }
    draw()
    const theme = new MutationObserver(draw)
    theme.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] })
    return () => theme.disconnect()
  })
</script>

<section class="retention" aria-label="Article position coverage">
  <strong>Article position coverage</strong>
  {#if retained}
    {@const share = Number(retained.saved * 10000n / retained.total) / 10000}
    <p class="summary">
      <strong>{number.format(retained.saved)} of {number.format(retained.total)} positions saved</strong>
      <span>({retained.saved > 0n && !share ? '<0.01%' : percentage.format(share)})</span>
    </p>
    <canvas class="track" bind:this={bar} width="1200" height="24" aria-hidden="true"></canvas>
    <span class="color-probe" bind:this={probe} aria-hidden="true"></span>
    <div class="endpoints">
      <span>Newest position{#if coverage?.newestObservedAt}<time datetime={coverage.newestObservedAt}>{coverage.newestObservedAt.slice(0, 10)}</time>{/if}</span>
      <span>Oldest position{#if coverage?.oldestObservedAt}<time datetime={coverage.oldestObservedAt}>{coverage.oldestObservedAt.slice(0, 10)}</time>{/if}</span>
    </div>
    <ul class="legend" aria-label="Timeline colors">
      <li><span class="key saved" aria-hidden="true"></span> Saved</li>
      <li><span class="key" aria-hidden="true"></span> {number.format(retained.total - retained.saved)} unsaved{retained.gaps ? ' across ' + number.format(retained.gaps) + (retained.gaps === 1 ? ' gap' : ' gaps') : ''}</li>
    </ul>
    <p class="muted">The bar follows article numbers. Small saved ranges appear as thin marks. A saved batch may contain positions without a header.</p>
  {:else if checking}
    <p class="muted">Checking provider retention…</p>
  {:else if coverage?.estimatedArticles === 0}
    <p class="muted">The provider reported no retained positions.</p>
  {:else}
    <p class="muted">Provider bounds are unavailable. Check coverage to load this timeline.</p>
  {/if}
</section>

<style>
  .retention {
    display: grid;
    gap: .5rem;
    min-inline-size: 0;
    margin-block-start: .75rem;
    padding-block-start: .75rem;
    border-block-start: 1px solid var(--line);
  }

  p { margin: 0; font-size: var(--t-small); }
  .summary span { color: var(--lichen); }

  .track {
    display: block;
    inline-size: 100%;
    block-size: 1.125rem;
    color: var(--timeline);
    background: var(--petrol-raised);
    border: 1px solid var(--control-line);
    border-radius: .375rem;
  }

  .endpoints, .legend {
    display: flex;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: .25rem .75rem;
    font-size: var(--t-small);
  }

  .endpoints span { color: var(--lichen); }
  .endpoints span:last-child { text-align: end; }
  time { display: block; color: var(--bone); }
  .legend { justify-content: flex-start; list-style: none; padding: 0; margin: 0; }
  .legend li { display: flex; align-items: center; gap: .375rem; }
  .key { inline-size: .75rem; block-size: .75rem; border: 1px solid var(--control-line); border-radius: .2rem; background: var(--petrol-raised); }
  .key.saved { background: var(--timeline); }
  .color-probe {
    position: absolute;
    inline-size: 0;
    block-size: 0;
    overflow: hidden;
    color: var(--sodium-text);
  }
</style>
