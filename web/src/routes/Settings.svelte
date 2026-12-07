<script lang="ts">
  import { onMount } from 'svelte'
  import { post, request } from '../lib/api'
  import type { components, paths } from '../lib/schema'

  type Value = string | number | boolean | string[] | null
  type Field = components['schemas']['ConfigField']
  type ConfigView = components['schemas']['ConfigView']
  type Engine = components['schemas']['EngineInfo']
  type Provider = components['schemas']['ProviderInfo']
  type Version = paths['/version']['get']['responses'][200]['content']['application/json']
  type EngineTest = components['schemas']['EngineTest']
  type TestState = { running: boolean; text: string; failed: boolean }
  type TestTarget = 'engines' | 'providers'

  const sourceLabels: Record<string, string> = {
    default: 'Default', file: 'Config file', env: 'Environment', 'env-file': 'Environment file', flag: 'Command-line flag',
  }
  const engineLabels: Record<string, string> = {
    easynews: 'Easynews', nzbindex: 'NZBIndex', binsearch: 'BinSearch', nzbking: 'NZBKing', directsearch: 'Direct search',
  }
  const groupLabels: Record<string, string> = {
    search: 'Search', engines: 'Engines', providers: 'Providers', sabnzbd: 'SABnzbd', easynews: 'Easynews credentials',
    log: 'Logging', check: 'Completeness checks', history: 'History', server: 'Server', data_dir: 'Storage',
  }
  const priorityNames: Record<number, string> = { [-100]: 'Default', [-2]: 'Paused', [-1]: 'Low', 0: 'Normal', 1: 'High', 2: 'Force' }

  let view = $state<ConfigView | null>(null)
  let drafts = $state<Record<string, Value>>({})
  let configError = $state('')
  let saveStatus = $state('')
  let saving = $state(false)
  let engines = $state<Engine[] | null>(null)
  let providers = $state<Provider[] | null>(null)
  let categories = $state<string[] | null>(null)
  let version = $state<Version | null>(null)
  let engineError = $state('')
  let providerError = $state('')
  let categoryError = $state('')
  let testState = $state<Record<TestTarget, Record<string, TestState>>>({ engines: {}, providers: {} })
  let shortcutStatus = $state('')
  let origin = $state('')

  const groups = $derived.by(() => {
    const grouped = new Map<string, Array<[string, Field]>>()
    for (const [path, field] of Object.entries(view?.fields ?? {})) {
      const name = path.split('.')[0]
      const fields = grouped.get(name) ?? []
      fields.push([path, field])
      grouped.set(name, fields)
    }
    return Object.entries(groupLabels).flatMap(([key, label]) => {
      const fields = grouped.get(key)
      return fields ? [{ key, label, fields }] : []
    })
  })
  const appBase = $derived(shareBase(view?.fields['server.base_url']?.value, origin))
  const browserExample = $derived(`${appBase}/search?header=EXAMPLE123`)
  const apiExample = $derived(`${appBase}/api/v1/search?header=EXAMPLE123`)
  const bookmarklet = $derived(makeBookmarklet(appBase))

  onMount(() => {
    origin = window.location.origin
    const pending = new AbortController()
    const signal = pending.signal
    void loadConfig(signal)
    void request<Engine[]>('/api/v1/engines', { signal }).then((items) => {
      engines = [...items].sort((left, right) => left.order - right.order)
    }).catch(() => { if (!signal.aborted) engineError = 'Could not load search engines.' })
    void request<Provider[]>('/api/v1/providers', { signal }).then((items) => { providers = items })
      .catch(() => { if (!signal.aborted) providerError = 'Could not load providers.' })
    void request<string[]>('/api/v1/sab/categories', { signal }).then((items) => { categories = items })
      .catch(() => { if (!signal.aborted) categoryError = 'Could not read categories. Check your SABnzbd connection.' })
    void request<Version>('/version', { signal }).then((info) => { version = info }).catch(() => {})
    return () => pending.abort()
  })

  async function loadConfig(signal?: AbortSignal) {
    configError = ''
    try {
      view = await request<ConfigView>('/api/v1/config', { signal })
    } catch {
      if (!signal?.aborted) configError = 'Could not load the configuration.'
    }
  }

  function formatValue(value: unknown) {
    if (value === null || value === undefined || value === '') return 'Empty'
    if (Array.isArray(value)) return value.length ? value.join(', ') : 'Empty'
    if (typeof value === 'boolean') return value ? 'On' : 'Off'
    return String(value)
  }

  function displayName(path: string) {
    const parts = path.split('.')
    const name = parts[parts.length - 1]
    const label = name.replaceAll('_', ' ')
    if (parts.length === 3) return `${engineLabels[parts[1]] ?? parts[1]} ${label}`
    return label.charAt(0).toUpperCase() + label.slice(1)
  }

  function savedValue(field: Field) {
    return Object.hasOwn(field, 'pending') ? field.pending : field.value
  }

  function editValue(path: string, field: Field) {
    return Object.hasOwn(drafts, path) ? drafts[path] : savedValue(field)
  }

  function edit(path: string, field: Field, value: Value) {
    saveStatus = ''
    if (JSON.stringify(value) === JSON.stringify(savedValue(field))) delete drafts[path]
    else drafts[path] = value
  }

  function buildPatch(values: Record<string, Value>) {
    const patch: Record<string, unknown> = Object.create(null)
    const lists = new Map<string, Map<string, Record<string, Value>>>()
    for (const [path, value] of Object.entries(values)) {
      const [section, name, field] = path.split('.')
      if (!name) {
        patch[section] = value
      } else if (field) {
        const entries = lists.get(section) ?? new Map<string, Record<string, Value>>()
        const item = entries.get(name) ?? { name }
        item[field] = value
        entries.set(name, item)
        lists.set(section, entries)
      } else {
        const fields = (patch[section] ??= Object.create(null)) as Record<string, Value>
        fields[name] = value
      }
    }
    for (const [section, entries] of lists) patch[section] = [...entries.values()]
    return patch
  }

  async function save(event: SubmitEvent) {
    event.preventDefault()
    if (saving || !Object.keys(drafts).length) return
    saving = true
    configError = ''
    saveStatus = ''
    try {
      view = await request<ConfigView>('/api/v1/config', {
        method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(buildPatch(drafts)),
      })
      drafts = {}
      saveStatus = view.restartRequired ? 'Changes saved. Restart nzb-scout to apply them.' : 'Changes saved.'
    } catch (error) {
      configError = error instanceof Error ? error.message : 'Could not save the configuration.'
    } finally {
      saving = false
    }
  }

  async function testConnection(target: TestTarget, name: string) {
    testState[target][name] = { running: true, text: 'Testing…', failed: false }
    try {
      const reply = await post<EngineTest>(`/api/v1/${target}/${encodeURIComponent(name)}/test`, {})
      testState[target][name] = {
        running: false, text: reply.ok ? `Connected in ${reply.latencyMs} ms` : (reply.error ?? 'Connection failed'), failed: !reply.ok,
      }
    } catch (error) {
      testState[target][name] = { running: false, text: error instanceof Error ? error.message : 'Connection failed', failed: true }
    }
  }

  function shareBase(value: unknown, fallback: string) {
    if (typeof value !== 'string' || !value) return fallback
    try {
      const url = new URL(value)
      return url.protocol === 'https:' || url.protocol === 'http:' ? url.href.replace(/\/$/, '') : fallback
    } catch {
      return fallback
    }
  }

  function makeBookmarklet(base: string) {
    return `javascript:(()=>{const value=prompt('Enter a header or NZBLNK link',String(window.getSelection()||'').trim());if(!value)return;const link=/^(web\\+)?nzblnk:/i.test(value);location.href=${JSON.stringify(base)}+(link?'/nzblnk?link=':'/search?header=')+encodeURIComponent(value)})()`
  }

  function registerHandler() {
    if (!navigator.registerProtocolHandler) {
      shortcutStatus = 'This browser cannot register an NZBLNK handler.'
      return
    }
    try {
      navigator.registerProtocolHandler('web+nzblnk', `${window.location.origin}/nzblnk?link=%s`)
      shortcutStatus = 'Follow your browser’s prompt to register the handler.'
    } catch {
      shortcutStatus = 'Your browser could not register the handler.'
    }
  }

  async function copy(value: string) {
    try {
      await navigator.clipboard.writeText(value)
      shortcutStatus = 'Copied the URL.'
    } catch {
      shortcutStatus = 'Select the URL and copy it manually.'
    }
  }
</script>

<svelte:head><title>Settings · nzb-scout</title></svelte:head>

<div class="page-heading"><h1>Settings</h1></div>

<section aria-labelledby="settings-engines">
  <h2 id="settings-engines">Search engines</h2>
  {#if engines?.length}
    <ul class="summary-list">
      {#each engines as engine (engine.name)}
        <li class="engine-row">
          <div>
            <strong>{engineLabels[engine.name] ?? engine.name}</strong>
            <span class="muted">{engine.enabled ? 'On' : 'Off'}</span>
            {#if engine.disabledReason}<p class="muted">{engine.disabledReason}</p>{/if}
            {#if engine.lastOk || engine.lastError || engine.p50Ms !== undefined}
              <p class="muted">
                {#if engine.healthy !== undefined}{engine.healthy ? 'Reachable.' : 'Connection failed.'} {/if}
                {#if engine.lastOk}Last success {new Date(engine.lastOk).toLocaleString()}. {/if}
                {#if engine.p50Ms !== undefined}Median {engine.p50Ms} ms. {/if}
                {#if engine.lastError}{engine.lastError}{/if}
              </p>
            {/if}
          </div>
          {#if engine.enabled && !engine.disabledReason}
            <button type="button" class="button-ghost" disabled={testState.engines[engine.name]?.running} onclick={() => testConnection('engines', engine.name)} aria-label={`Test ${engineLabels[engine.name] ?? engine.name}`}>Test</button>
          {/if}
          {#if testState.engines[engine.name]}
            <p role="status" class="connection-test" class:failed={testState.engines[engine.name].failed}>{testState.engines[engine.name].text}</p>
          {/if}
        </li>
      {/each}
    </ul>
  {:else}
    <p class="muted">{engineError || (engines ? 'No search engines are available.' : 'Loading search engines…')}</p>
  {/if}
</section>

<section aria-labelledby="settings-providers">
  <h2 id="settings-providers">Providers</h2>
  {#if providers?.length}
    <ul class="summary-list">
      {#each providers as provider (provider.name)}
        <li class="provider-row">
          <div>
            <strong>{provider.name}</strong><span class="mono">{provider.host}</span>
            <p class="muted">{provider.connections} {provider.connections === 1 ? 'connection' : 'connections'}</p>
            {#if provider.disabledReason}<p class="muted">{provider.disabledReason}</p>{/if}
          </div>
          {#if !provider.disabledReason}
            <button type="button" class="button-ghost" disabled={testState.providers[provider.name]?.running} onclick={() => testConnection('providers', provider.name)} aria-label={`Test connection to ${provider.name}`}>Test connection</button>
          {/if}
          {#if testState.providers[provider.name]}
            <p role="status" class="connection-test" class:failed={testState.providers[provider.name].failed}>{testState.providers[provider.name].text}</p>
          {/if}
        </li>
      {/each}
    </ul>
  {:else}
    <p class="muted">{providerError || (providers ? 'No providers are configured.' : 'Loading providers…')}</p>
  {/if}
</section>

<section aria-labelledby="settings-sabnzbd">
  <h2 id="settings-sabnzbd">SABnzbd</h2>
  <dl class="connection-info">
    <dt>URL</dt><dd class="mono">{formatValue(view?.fields['sabnzbd.url']?.value)}</dd>
    <dt>Connection</dt><dd>{categories ? 'Reachable' : categoryError || 'Checking…'}</dd>
    {#if categories}
      <dt>Categories</dt><dd>{categories.length ? categories.join(', ') : 'No categories configured'}</dd>
    {/if}
  </dl>
</section>

<section aria-labelledby="settings-configuration">
  <h2 id="settings-configuration">Configuration</h2>
  {#if configError}<p role="alert" class="failed">{configError}</p>{/if}
  {#if view}
    {#if view.restartRequired}
      <p class="pending-note">Saved changes will take effect after restart.</p>
    {/if}
    <form onsubmit={save}>
      <fieldset disabled={saving} aria-labelledby="settings-configuration">
        {#each groups as group (group.key)}
          <details open={group.key === 'search'}>
            <summary>{group.label}</summary>
            {#each group.fields as [path, field] (path)}
              {@const fieldId = `config-${path}`}
              {@const value = editValue(path, field)}
              <div class="config-row">
                <div class="field-label">
                  {#if field.editable && field.set === undefined}<label for={fieldId}>{displayName(path)}</label>
                  {:else}<strong>{displayName(path)}</strong>{/if}
                  <p id={`${fieldId}-source`} class="muted">{sourceLabels[field.source] ?? field.source}{#if field.reason}<br />{field.reason}{/if}</p>
                </div>
                <div class="field-control">
                  {#if field.set !== undefined}
                    <span>{field.set ? 'Set' : 'Empty'}</span>
                  {:else if field.editable}
                    {#if typeof field.value === 'boolean'}
                      <input id={fieldId} type="checkbox" checked={value === true} aria-describedby={`${fieldId}-source`} onchange={(event) => edit(path, field, event.currentTarget.checked)} />
                    {:else if path === 'sabnzbd.priority'}
                      <select id={fieldId} value={String(value ?? '')} aria-describedby={`${fieldId}-source`} onchange={(event) => edit(path, field, Number(event.currentTarget.value))}>
                        {#each [-100, -2, -1, 0, 1, 2] as priority (priority)}<option value={String(priority)}>{priorityNames[priority]}</option>{/each}
                      </select>
                    {:else if path === 'log.level' || path === 'log.format'}
                      <select id={fieldId} value={String(value ?? '')} aria-describedby={`${fieldId}-source`} onchange={(event) => edit(path, field, event.currentTarget.value)}>
                        {#each path === 'log.level' ? ['debug', 'info', 'warn', 'error'] : ['json', 'text'] as option (option)}<option value={option}>{option}</option>{/each}
                      </select>
                    {:else if typeof field.value === 'number'}
                      <input id={fieldId} type="number" step="any" required value={String(value ?? '')} aria-describedby={`${fieldId}-source`} oninput={(event) => edit(path, field, event.currentTarget.value === '' ? null : event.currentTarget.valueAsNumber)} />
                    {:else if Array.isArray(field.value) || path === 'check.providers'}
                      <input id={fieldId} type="text" value={Array.isArray(value) ? value.join(', ') : ''} aria-describedby={`${fieldId}-source`} onblur={(event) => edit(path, field, event.currentTarget.value.split(',').map((item) => item.trim()).filter(Boolean))} />
                    {:else}
                      <input id={fieldId} type="text" value={String(value ?? '')} aria-describedby={`${fieldId}-source`} oninput={(event) => edit(path, field, event.currentTarget.value)} />
                    {/if}
                  {:else}
                    <span class="mono field-readonly">{formatValue(field.value)}</span>
                  {/if}
                  {#if field.set === undefined && Object.hasOwn(field, 'pending')}
                    <p class="field-note">Active {formatValue(field.value)}. After restart {formatValue(field.pending)}.</p>
                  {/if}
                </div>
              </div>
            {/each}
          </details>
        {/each}
        <div class="form-actions config-actions">
          <button type="submit" class="button-ghost" disabled={!Object.keys(drafts).length}>{saving ? 'Saving…' : 'Save changes'}</button>
          {#if Object.keys(drafts).length}<button type="button" class="button-ghost" onclick={() => { drafts = {}; configError = '' }}>Discard edits</button>{/if}
        </div>
      </fieldset>
      {#if saveStatus}<p role="status">{saveStatus}</p>{/if}
    </form>
  {:else if configError}
    <button type="button" class="button-ghost" onclick={() => loadConfig()}>Try again</button>
  {:else}
    <p class="muted" role="status">Loading configuration…</p>
  {/if}
</section>

{#if appBase}
  <section aria-labelledby="settings-shortcuts">
    <h2 id="settings-shortcuts">Shortcuts</h2>
    <div class="shortcut-actions">
      <a class="button-ghost" href={bookmarklet} draggable="true">nzb-scout bookmarklet</a>
      <button type="button" class="button-ghost" onclick={registerHandler}>Register NZBLNK handler</button>
    </div>
    <p class="muted">Drag the bookmarklet to your bookmarks bar. Browser registration uses <code>web+nzblnk</code>.</p>
    <div class="url-example">
      <label for="browser-example">Browser search URL</label>
      <div><input id="browser-example" class="mono" readonly value={browserExample} onfocus={(event) => event.currentTarget.select()} /><button type="button" class="button-ghost" onclick={() => copy(browserExample)} aria-label="Copy browser search URL">Copy</button></div>
    </div>
    <div class="url-example">
      <label for="api-example">API search URL</label>
      <div><input id="api-example" class="mono" readonly value={apiExample} onfocus={(event) => event.currentTarget.select()} /><button type="button" class="button-ghost" onclick={() => copy(apiExample)} aria-label="Copy API search URL">Copy</button></div>
    </div>
    {#if shortcutStatus}<p role="status">{shortcutStatus}</p>{/if}
  </section>
{/if}

{#if version}
  <footer class="muted">
    <span>nzb-scout {version.version}</span>
    {#if version.commit && version.commit !== 'unknown'}<span>Commit <code>{version.commit.slice(0, 12)}</code></span>{/if}
    {#if version.buildDate && version.buildDate !== 'unknown'}<span>Built <time datetime={version.buildDate}>{new Date(version.buildDate).toLocaleDateString()}</time></span>{/if}
  </footer>
{/if}

<style>
  section { margin-block: 24px; }
  section > h2 { margin-bottom: 8px; }
  .summary-list { border-block-start: 1px solid var(--line); list-style: none; margin: 0; padding: 0; }
  .engine-row, .provider-row { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 4px 16px; border-bottom: 1px solid var(--line); padding-block: 8px; align-items: center; overflow-wrap: anywhere; }
  .summary-list strong { margin-right: 8px; }
  .summary-list p { margin: 4px 0 0; }
  .connection-test { grid-column: 1 / -1; }
  .connection-info { display: grid; grid-template-columns: minmax(5rem, auto) minmax(0, 1fr); gap: 4px 16px; margin: 0; }
  .connection-info dd { margin: 0; overflow-wrap: anywhere; }
  .connection-info dt { color: var(--lichen); }
  fieldset { padding: 0; border: 0; min-inline-size: 0; margin: 0; }
  details { border-top: 1px solid var(--line); }
  details:last-of-type { border-bottom: 1px solid var(--line); }
  summary { padding-block: 8px; font-weight: 600; cursor: pointer; }
  .config-row { display: grid; grid-template-columns: minmax(9rem, 1fr) minmax(0, 1.3fr); gap: 12px; border-top: 1px solid var(--line); padding-block: 8px; align-items: baseline; }
  .field-label p { margin: 4px 0 0; font-size: var(--t-small); }
  .field-control input:not([type='checkbox']), .field-control select { width: 100%; }
  .field-control input[type='checkbox'] { inline-size: 1.2rem; block-size: 1.2rem; }
  .field-readonly { overflow-wrap: anywhere; }
  .field-note { margin: 4px 0 0; color: var(--lichen); font-size: var(--t-small); }
  .config-actions { margin-top: 12px; }
  .failed { color: var(--signal-text); }
  .pending-note { font-weight: 600; }
  .shortcut-actions, footer { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
  .url-example { margin-block: 8px; }
  .url-example > div { display: flex; gap: 8px; margin-top: 4px; }
  .url-example input { min-width: 0; flex: 1; }
  footer { border-top: 1px solid var(--line); padding-block: 12px; font-size: var(--t-small); }
  @media (max-width: 639px) {
    summary { min-height: 44px; }
    .config-row { grid-template-columns: minmax(0, 1fr); gap: 4px; }
    .config-row:has(input[type='checkbox']) label { display: inline-flex; min-height: 44px; align-items: center; }
  }
</style>
