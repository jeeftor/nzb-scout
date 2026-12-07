<script lang="ts">
  import { onMount } from 'svelte'
  import { post, request } from '../lib/api'
  import type { components } from '../lib/schema'

  type Result = components['schemas']['Result']
  type Send = components['schemas']['SendRecord']

  let {
    result, initialName, initialPassword, initialCategory, onClose, onSent, download,
  }: {
    result: Result
    initialName: string
    initialPassword: string
    initialCategory: string
    onClose: () => void
    onSent: (record: Send) => void
    download: (id: string, includePassword: boolean) => Promise<void>
  } = $props()

  let dialog: HTMLDialogElement
  let name = $state('')
  let password = $state('')
  let category = $state('')
  let priority = $state('')
  let paused = $state(false)
  let includePassword = $state(false)
  let categories = $state<string[]>([])
  let error = $state('')
  let categoryError = $state(false)
  let sending = $state(false)
  let downloading = $state(false)

  onMount(() => {
    const previous = document.activeElement
    const controller = new AbortController()
    name = initialName
    password = initialPassword
    category = initialCategory
    dialog.showModal()
    dialog.querySelector('input')?.focus()
    request<string[]>('/api/v1/sab/categories', { signal: controller.signal })
      .then((items) => { categories = items.filter((item) => item !== '*') })
      .catch(() => { if (!controller.signal.aborted) categoryError = true })
    return () => {
      controller.abort()
      if (dialog?.open) dialog.close()
      if (previous instanceof HTMLElement) previous.focus()
    }
  })

  function close() {
    if (!sending) dialog.close()
  }

  async function submit(event: SubmitEvent) {
    event.preventDefault()
    if (sending) return
    sending = true
    error = ''
    try {
      const sent = await post<Send>(`/api/v1/results/${encodeURIComponent(result.id)}/send`, {
        name: name.trim() || undefined,
        password: password || undefined,
        category: category || undefined,
        priority: priority === '' ? undefined : Number(priority),
        paused,
      })
      onSent(sent)
      dialog.close()
    } catch (failure) {
      error = failure instanceof Error ? failure.message : 'The NZB could not be sent.'
    } finally {
      sending = false
    }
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
  onclose={onClose}
  oncancel={(event) => { if (sending) event.preventDefault() }}
>
  <div class="drawer-heading">
    <h2 id="send-drawer-title">Send to SABnzbd</h2>
    <button type="button" class="button-ghost" onclick={close} disabled={sending}>Close</button>
  </div>
  <p class="mono drawer-subject">{result.subject}</p>

  <form onsubmit={submit}>
    <label>Name <input bind:value={name} maxlength="512" /></label>
    <label>Password <input type="password" bind:value={password} autocomplete="off" maxlength="512" /></label>
    <label>
      Category
      <select bind:value={category}>
        <option value="">Default</option>
        {#if initialCategory && !categories.includes(initialCategory)}
          <option value={initialCategory}>{initialCategory}</option>
        {/if}
        {#each categories as item}
          <option value={item}>{item}</option>
        {/each}
      </select>
    </label>
    {#if categoryError}<p class="muted">Categories are unavailable. You can use the default category.</p>{/if}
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
    <label class="inline-checkbox"><input type="checkbox" bind:checked={paused} /> Start paused</label>

    {#if error}<p class="search-error" role="alert">{error}</p>{/if}
    <div class="drawer-actions">
      <button type="submit" class="button-primary" disabled={sending}>{sending ? 'Sending…' : 'Send to SABnzbd'}</button>
      <button type="button" onclick={saveNZB} disabled={downloading}>{downloading ? 'Downloading…' : 'Download NZB'}</button>
    </div>
    <label class="inline-checkbox"><input type="checkbox" bind:checked={includePassword} /> Include password in filename</label>
  </form>
</dialog>

<style>
  .drawer-heading, .drawer-actions {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: .75rem;
    flex-wrap: wrap;
  }
  .drawer-heading h2 { margin: 0; }
  .drawer-subject { overflow-wrap: anywhere; }
  form { display: grid; gap: .75rem; }
  label:not(.inline-checkbox) { display: grid; gap: .25rem; }
  .inline-checkbox { display: flex; align-items: center; gap: .5rem; min-height: 2.75rem; }
  .drawer-actions { justify-content: start; }
</style>
