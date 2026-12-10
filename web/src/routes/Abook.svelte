<script lang="ts">
  import { onMount } from 'svelte'
  import { request } from '../lib/api'
  import type { components } from '../lib/schema'

  type Books = components['schemas']['AbookBooks']
  type Status = components['schemas']['AbookStatus']

  let draft = $state({ title: '', author: '', narrator: '', series: '', board: '' })
  const filterLabels = { title: 'Title', author: 'Author', narrator: 'Narrator', series: 'Series', board: 'Board' }
  const filterNames = Object.keys(filterLabels) as (keyof typeof filterLabels)[]
  let configured = $state<boolean>()
  let connectionError = $state('')
  let submitted = $state<string>()
  let items = $state<Books['items']>([])
  let nextBefore = $state<string | null>(null)
  let loading = $state(false)
  let error = $state('')
  let searched = $state(false)
  const lifetime = new AbortController()
  const sessionTTL = 10 * 60 * 1000
  let userscriptConnected = $state(false)
  let session = $state<'signed-in' | 'signed-out'>()
  let sessionExpiry: ReturnType<typeof setTimeout>

  function receiveSession(event: Event) {
    if (!(event instanceof CustomEvent) || typeof event.detail !== 'string') return
    try {
      const value: unknown = JSON.parse(event.detail)
      userscriptConnected = true
      clearTimeout(sessionExpiry)
      session = undefined
      if (!value || typeof value !== 'object' || !('state' in value) || !('at' in value)) return
      const { state, at } = value
      if ((state !== 'signed-in' && state !== 'signed-out') || typeof at !== 'number' || !Number.isFinite(at)) return
      const age = Date.now() - at
      if (age < 0 || age >= sessionTTL) return
      session = state
      sessionExpiry = setTimeout(() => { session = undefined }, sessionTTL - age)
    } catch {
      // Ignore invalid reports from the page.
    }
  }

  onMount(() => {
    window.addEventListener('nzb-scout:abook-session', receiveSession, { signal: lifetime.signal })
    window.dispatchEvent(new Event('nzb-scout:request-abook-session'))
    const params = new URLSearchParams(location.search)
    for (const name of filterNames) {
      const value = params.get(name)?.trim()
      if (value) draft[name] = value.slice(0, 120)
    }
    const autoSearch = params.get('auto') === '1'
    void request<Status>('/api/v1/abook/status', { signal: lifetime.signal })
      .then((status) => {
        configured = status.configured
        if (autoSearch && status.configured) search()
      })
      .catch(() => {
        if (!lifetime.signal.aborted) connectionError = 'Could not load the abook.link connection status.'
      })
    return () => {
      lifetime.abort()
      clearTimeout(sessionExpiry)
    }
  })

  const draftFilters = $derived.by(() => {
    const filters = new URLSearchParams()
    for (const name of filterNames) {
      const value = draft[name].trim()
      if (value) filters.set(name, value)
    }
    return filters
  })

  const appliedFilters = $derived.by(() => {
    const filters = new URLSearchParams(submitted)
    return filterNames.flatMap((name) => {
      const value = filters.get(name)
      return value ? [`${filterLabels[name]} ${value}`] : []
    }).join(' · ')
  })

  function search(event?: SubmitEvent) {
    event?.preventDefault()
    if (loading || !draftFilters.size) return

    const filters = draftFilters
    submitted = filters.toString()
    history.replaceState(null, '', `/abook?${submitted}`)
    items = []
    nextBefore = null
    searched = false
    void load(filters)
  }

  function loadMore() {
    if (loading || !submitted || !nextBefore) return
    const filters = new URLSearchParams(submitted)
    filters.set('before', nextBefore)
    void load(filters)
  }

  async function load(filters: URLSearchParams) {
    loading = true
    error = ''
    try {
      const page = await request<Books>('/api/v1/abook/books?' + filters, { signal: lifetime.signal })
      items = [...items, ...page.items]
      nextBefore = page.nextBefore
      searched = true
    } catch (cause) {
      if (!lifetime.signal.aborted) {
        error = cause instanceof Error ? cause.message : 'Could not load the abook.link catalogue.'
      }
    } finally {
      if (!lifetime.signal.aborted) loading = false
    }
  }
</script>

<div class="catalogue">
  <header>
    <h1>abook.link</h1>
    <p class="muted">Find a release and open the discussion. After you thank the post, use Search in nzb-scout.</p>
  </header>

  {#if connectionError}
    <p role="alert">{connectionError}</p>
  {:else if configured === undefined}
    <p class="muted" role="status">Checking catalogue setup…</p>
  {:else if !configured}
    <div class="catalogue-panel">
      <p>Catalogue search requires an abook.link API key. Set a read-only developer key in Settings.</p>
      <a href="/settings#abook-link">Open connection settings</a>
    </div>
  {:else}
    <div class="sign-in-note">
      <p role="status">
        {#if session === 'signed-in'}
          <strong>Recently signed in to abook.link.</strong>
        {:else if session === 'signed-out'}
          <strong>Sign in to abook.link</strong> before opening discussions.
        {:else}
          <strong>Forum sign-in is unverified.</strong>
          Discussion links require a signed-in browser.
        {/if}
      </p>
      <a href="https://abook.link/?nzb_scout_check=1" target="_blank" rel="noopener noreferrer">Check sign-in</a>
      {#if !userscriptConnected}
        <a href="/user-script">Install or update the userscript</a>
      {/if}
    </div>
    <form class="catalogue-panel" aria-label="Search abook.link" onsubmit={search}>
      <div class="filters">
        <label>Title<input bind:value={draft.title} maxlength="120" type="search" /></label>
        <label>Author<input bind:value={draft.author} maxlength="120" type="search" /></label>
      </div>
      <details>
        <summary>More filters</summary>
        <div class="filters optional">
          <label>Narrator<input bind:value={draft.narrator} maxlength="120" aria-describedby="abook-narrator-note" /></label>
          <label>Series<input bind:value={draft.series} maxlength="120" /></label>
          <label>Board slug<input bind:value={draft.board} maxlength="120" aria-describedby="abook-board-note" /></label>
          <p class="muted" id="abook-board-note">Use the slug from the board's forum URL, such as kids-children-12.</p>
        </div>
        <p class="muted" id="abook-narrator-note">Narrator matches releases that include narrator metadata.</p>
      </details>
      <button class="button-action" type="submit" disabled={loading || !draftFilters.size}>Search catalogue</button>
    </form>

    {#if error && !items.length}<p role="alert">{error}</p>{/if}
    {#if loading && !items.length}<p class="muted" role="status">Searching the catalogue…</p>{/if}

    {#if submitted}
      <section class="catalogue-panel" aria-labelledby="abook-results">
        <h2 id="abook-results">Catalogue results</h2>
        <p class="muted metadata"><strong>Applied filters</strong> · {appliedFilters}</p>
        {#if draftFilters.toString() !== submitted}
          <p class="muted metadata">Submit your changes to update these results.</p>
        {/if}
        {#if searched && !items.length}
          <p class="muted" role="status">No releases found.</p>
        {:else if items.length}
          <ul>
            {#each items as item}
              <li>
                <h3>{item.book?.title || item.subject}</h3>
                {#if item.book?.author || item.book?.narrator || item.book?.series || item.book?.year}
                  <p class="muted metadata">
                    {[
                      item.book?.author,
                      item.book?.narrator ? 'Narrated by ' + item.book.narrator : undefined,
                      item.book?.series,
                      item.book?.year,
                    ].filter(Boolean).join(' · ')}
                  </p>
                {/if}
                {#if item.board?.child?.name || item.board?.name || item.board?.child?.slug || item.board?.slug}
                  <p class="muted metadata">{item.board.child?.name || item.board.child?.slug || item.board.name || item.board.slug}</p>
                {/if}
                <a class="discussion" href={item.url} target="_blank" rel="noopener noreferrer">Open discussion<span class="sr-only"> for {item.book?.title || item.subject}</span></a>
              </li>
            {/each}
          </ul>
          {#if nextBefore}
            <div class="pagination">
              <button type="button" class="button-ghost" disabled={loading} onclick={loadMore}>Load more</button>
              {#if loading}<p class="muted" role="status">Loading more releases…</p>{/if}
              {#if error}<p role="alert">{error}</p>{/if}
            </div>
          {/if}
        {/if}
      </section>
    {/if}
  {/if}
</div>

<style>
  .catalogue { display: grid; gap: 1rem; max-inline-size: 64rem; margin-inline: auto; }
  h1, h2, h3, p { margin: 0; }
  header { display: grid; gap: .375rem; }
  .catalogue-panel {
    display: grid;
    gap: .875rem;
    padding: clamp(.875rem, 2.5vw, 1.5rem);
    border: 1px solid var(--line);
    border-radius: var(--panel-radius);
    background: var(--petrol-raised);
    overflow-wrap: anywhere;
  }
  .sign-in-note {
    padding: .75rem 1rem;
    border: 1px solid var(--line);
    border-radius: var(--panel-radius);
    background: var(--surface-subtle);
  }
  .filters, label { display: grid; gap: .375rem; }
  .filters { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: .75rem; }
  .optional { grid-template-columns: repeat(3, minmax(0, 1fr)); margin-block: .75rem .375rem; }
  button { justify-self: start; }
  .sign-in-note p { margin: 0 0 .375rem; }
  .sign-in-note a + a { margin-inline-start: .75rem; }
  .pagination { display: grid; gap: .5rem; }
  summary { cursor: pointer; }
  ul { list-style: none; padding: 0; margin: 0; }
  li { display: grid; gap: .25rem; padding-block: .75rem; border-block-start: 1px solid var(--line); }
  .metadata, details > p { font-size: var(--t-small); }
  .discussion { justify-self: start; font-size: var(--t-small); }
  .sr-only { position: absolute; inline-size: 1px; block-size: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }

  @media (max-width: 639px) {
    .filters, .optional { grid-template-columns: minmax(0, 1fr); }
  }
</style>
