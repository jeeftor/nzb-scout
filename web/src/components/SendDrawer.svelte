<script lang="ts">
  import EnvironmentText from './EnvironmentText.svelte'
  import { onMount } from 'svelte'
  import { post, request } from '../lib/api'
  import { sabCategoryChoices } from '../lib/sabCategories'
  import { embedded, inFrame, postToEmbedder } from '../lib/embed'
  import type { components } from '../lib/schema'

  type Result = components['schemas']['Result']
  type Send = components['schemas']['SendRecord']

  let {
    result, initialName, initialPassword, initialCategory, board, mappedCategory = '', defaultCategory = '', visibleCategories = [], canRememberBoard = false, closable = false, clientName = 'SABnzbd', refreshCapabilities, onRemember, onClose, onSent, download,
  }: {
    result: Result
    initialName: string
    initialPassword: string
    initialCategory: string
    board?: string
    mappedCategory?: string
    defaultCategory?: string
    visibleCategories?: string[]
    canRememberBoard?: boolean
    closable?: boolean
    clientName?: string
    refreshCapabilities: (signal: AbortSignal) => Promise<unknown>
    onRemember: (board: string, category: string) => void
    onClose: () => void
    onSent: (record: Send) => void
    download: (id: string, includePassword: boolean) => Promise<void>
  } = $props()

  let dialog: HTMLDialogElement
  let name = $state('')
  let password = $state('')
  let category = $state('')
  let remember = $state(false)
  let categoryTouched = $state(false)
  let refreshingBoard = $state(false)
  let priority = $state('')
  let paused = $state(false)
  let includePassword = $state(false)
  let categories = $state<string[]>([])
  let error = $state('')
  let categoryState = $state<'loading' | 'ready' | 'unavailable'>('loading')
  let sending = $state(false)
  let downloading = $state(false)
  const limited = $derived(visibleCategories.length > 0)
  const categoryChoices = $derived(limited ? categories.filter((item) => visibleCategories.includes(item)) : categories)
  const canRemember = $derived(!!board && canRememberBoard && category !== mappedCategory && categoryChoices.includes(category))
  const forumChoice = $derived(initialCategory ? '' : mappedCategory)
  const checkingCategories = $derived((limited || !!forumChoice) && categoryState === 'loading')
  const waitingForBoard = $derived(refreshingBoard && !initialCategory && !categoryTouched)
  const linkChoiceUnavailable = $derived(limited && !checkingCategories && initialCategory !== '' &&
    initialCategory !== '*' && !categoryChoices.includes(initialCategory))
  const bypassAppDefault = $derived(limited && defaultCategory !== '' && defaultCategory !== '*' && !categoryChoices.includes(defaultCategory))
  const defaultLabel = $derived.by(() => {
    if (initialCategory === '*' || bypassAppDefault || defaultCategory === '*') return `${clientName} default`
    return defaultCategory ? `Default (${defaultCategory})` : `${clientName} default`
  })

  $effect(() => {
    if (categoryState !== 'ready') return
    if (categoryTouched) {
      if (limited && category && !categoryChoices.includes(category)) {
        category = ''
        remember = false
      }
      return
    }
    const preferred = initialCategory || mappedCategory
    if (categoryChoices.includes(preferred)) category = preferred
    else if (limited || !initialCategory || initialCategory === '*') category = ''
  })

  onMount(() => {
    const previous = document.activeElement
    const controller = new AbortController()
    name = initialName
    password = initialPassword
    category = limited || initialCategory === '*' ? '' : initialCategory
    dialog.showModal()
    dialog.querySelector('input')?.focus()
    if (board) {
      refreshingBoard = true
      void refreshCapabilities(controller.signal).finally(() => {
        if (!controller.signal.aborted) refreshingBoard = false
      })
    }
    request<string[]>('/api/v1/sab/categories', { signal: controller.signal })
      .then((items) => {
        categories = sabCategoryChoices(items)
        categoryState = 'ready'
      })
      .catch(() => { if (!controller.signal.aborted) categoryState = 'unavailable' })
    return () => {
      controller.abort()
      if (dialog?.open) dialog.close()
      if (previous instanceof HTMLElement) previous.focus()
    }
  })

  function close() {
    if (!sending) onClose()
  }

  async function submit(event: SubmitEvent) {
    event.preventDefault()
    await performSend(embedded && closable)
  }

  async function performSend(closeAfter: boolean) {
    if (sending || checkingCategories || waitingForBoard) return
    sending = true
    error = ''
    try {
      const resultPath = `/api/v1/results/${encodeURIComponent(result.id)}`
      const options = {
        name: name.trim() || undefined,
        password: password || undefined,
        category: category || selectedDefault(),
        priority: priority === '' ? undefined : Number(priority),
        paused,
      }
      if (remember && canRemember && board) {
        const selected = category
        try {
          await post<void>(`${resultPath}/board-category`, { category: selected })
        } catch (failure) {
          const detail = failure instanceof Error ? failure.message : 'The setting could not be updated.'
          error = `Could not remember the category. ${detail} Uncheck the option to use this category for this send only.`
          return
        }
        onRemember(board, selected)
        remember = false
      }
      const sent = await post<Send>(`${resultPath}/send`, options)
      onSent(sent)
      onClose()
      if (closeAfter) {
        if (inFrame()) postToEmbedder('close')
        else window.close()
      }
    } catch (failure) {
      error = failure instanceof Error ? failure.message : 'The NZB could not be sent.'
    } finally {
      sending = false
    }
  }

  function selectedDefault() {
    if (initialCategory === '*') return '*'
    return bypassAppDefault ? '' : undefined
  }

  async function saveNZB() {
    downloading = true
    error = ''
    try {
      await download(result.id, includePassword)
    } catch (failure) {
      error = failure instanceof Error ? failure.message : 'The NZB could not be downloaded.'
    } finally {
      downloading = false
    }
  }
</script>

<dialog
  class="send-drawer"
  bind:this={dialog}
  aria-labelledby="send-drawer-title"
  oncancel={(event) => { event.preventDefault(); close() }}
>
  <div class="drawer-header">
    <div class="drawer-heading">
      <h2 id="send-drawer-title">Send to {clientName}</h2>
      <button type="button" class="button-ghost" onclick={close} disabled={sending}>Close</button>
    </div>
    <p class="mono drawer-subject">{result.subject}</p>
    {#if board}
      <p class="drawer-board">abook.link board <a href={`https://abook.link/t/${encodeURIComponent(board)}`} target="_blank" rel="noopener noreferrer">{board}</a></p>
    {/if}
  </div>

  <form onsubmit={submit}>
    <div class="drawer-fields">
      <label>Name <input bind:value={name} maxlength="512" /></label>
      <label>Password <input type="text" bind:value={password} autocomplete="off" spellcheck="false" autocapitalize="off" maxlength="512" /></label>
      <div class="drawer-options">
        <label>
          Category
          <select bind:value={category} disabled={checkingCategories || sending} onchange={() => { categoryTouched = true; remember = false }}>
            <option value="">{defaultLabel}</option>
            {#if !limited && initialCategory && initialCategory !== '*' && !categories.includes(initialCategory)}
              <option value={initialCategory}>{initialCategory}</option>
            {/if}
            {#each categoryChoices as item (item)}
              <option value={item}>{item}</option>
            {/each}
          </select>
        </label>
        <label>
          Priority
          <select bind:value={priority}>
            <option value="">Default</option>
            <option value="-1">Low</option>
            <option value="0">Normal</option>
            <option value="1">High</option>
            <option value="2">Force</option>
          </select>
        </label>
      </div>
      {#if checkingCategories}
        <p class="muted" role="status">Loading {clientName} categories…</p>
      {:else if waitingForBoard}
        <p class="muted" role="status">Loading the saved board category…</p>
      {:else if categoryState === 'unavailable'}
        <p class="muted" role="status">Categories are unavailable. You can use the default shown above.</p>
      {:else if limited && !categoryChoices.length}
        <p class="muted">None of the selected categories are available. You can use the default shown above.</p>
      {/if}
      {#if linkChoiceUnavailable}
        <p class="muted" role="status">The category requested by this link is not available in the drawer. Choose a listed option or use the default shown above.</p>
      {/if}
      {#if forumChoice && categoryState === 'ready' && !categoryChoices.includes(forumChoice)}
        <p class="muted" role="status">This forum’s mapped category is unavailable. Choose a listed option or use the default shown above.</p>
      {/if}
      {#if canRemember}
        <label class="inline-checkbox"><input type="checkbox" bind:checked={remember} disabled={sending} /> Remember this category for this board</label>
      {/if}
      <label class="inline-checkbox"><input type="checkbox" bind:checked={paused} /> Start paused</label>
    </div>

    <div class="drawer-footer">
      {#if error}<p class="search-error" role="alert"><EnvironmentText text={error} /></p>{/if}
      <div class="drawer-actions">
        <button type="submit" class="button-primary" disabled={sending || checkingCategories || waitingForBoard}>{sending ? 'Sending…' : `Send to ${clientName}`}</button>
        {#if closable && !embedded}
          <button type="button" onclick={() => performSend(true)} disabled={sending || checkingCategories || waitingForBoard}>{sending ? 'Sending…' : 'Send & Close'}</button>
        {/if}
        <button type="button" onclick={saveNZB} disabled={downloading}>{downloading ? 'Downloading…' : 'Download NZB'}</button>
      </div>
      <label class="inline-checkbox"><input type="checkbox" bind:checked={includePassword} /> Include archive password in downloaded filename</label>
    </div>
  </form>
</dialog>

<style>
  .send-drawer[open] {
    --drawer-gutter: clamp(1rem, 3vw, 1.5rem);
    display: flex;
    flex-direction: column;
    padding: 0;
    overflow: hidden;
    animation: reveal-drawer 160ms ease-out;
  }
  .drawer-header, .drawer-fields, .drawer-footer { padding: var(--drawer-gutter); }
  .drawer-header, .drawer-footer { flex: none; }
  .drawer-header { border-block-end: 1px solid var(--line); }
  .drawer-heading {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: .5rem;
  }
  .drawer-heading h2 { margin: 0; font-size: var(--t-lead); font-weight: 750; }
  .drawer-subject { margin-block: .75rem 0; color: var(--lichen); overflow-wrap: anywhere; }
  .drawer-board { margin-block: .5rem 0; color: var(--lichen); font-size: var(--t-small); overflow-wrap: anywhere; }
  form { display: flex; flex: 1 1 auto; flex-direction: column; min-block-size: 0; }
  .drawer-fields { display: grid; flex: 1 1 auto; min-block-size: 0; align-content: start; gap: 1rem; overflow-y: auto; overscroll-behavior: contain; }
  .drawer-fields p { margin: 0; }
  .drawer-options { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: .75rem; }
  label:not(.inline-checkbox) { display: grid; min-inline-size: 0; gap: .375rem; }
  .inline-checkbox { display: flex; align-items: center; gap: .5rem; min-height: 2.75rem; }
  .inline-checkbox input { flex: none; }
  .drawer-footer { border-block-start: 1px solid var(--line); background: var(--surface-subtle); }
  .drawer-actions { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: .5rem; }
  .drawer-footer .inline-checkbox { margin-block: .375rem -.25rem; }
  .search-error { color: var(--signal-text); overflow-wrap: anywhere; }
  @keyframes reveal-drawer {
    from { opacity: 0; transform: translateY(.375rem); }
    to { opacity: 1; transform: translateY(0); }
  }
  @media (min-width: 1024px) {
    .send-drawer[open] {
      inset: 1rem 1rem auto auto;
      max-block-size: calc(100dvh - 2rem);
      border-radius: var(--panel-radius);
    }
  }
  @media (max-height: 500px) {
    .send-drawer[open] { overflow-y: auto; }
    .drawer-subject {
      display: -webkit-box;
      -webkit-box-orient: vertical;
      -webkit-line-clamp: 2;
      line-clamp: 2;
      overflow: hidden;
    }
    form, .drawer-fields { flex: none; }
    .drawer-fields { overflow: visible; }
  }
  @media (max-width: 1023px) {
    .drawer-footer { padding-block-end: max(var(--drawer-gutter), env(safe-area-inset-bottom)); }
  }
</style>
