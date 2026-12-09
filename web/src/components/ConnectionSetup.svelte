<script lang="ts">
  import EnvironmentText from './EnvironmentText.svelte'
  import { onDestroy, onMount, tick } from 'svelte'
  import { readAbookBoards, saveAbookBoards } from '../lib/abookBoards'
  import { request } from '../lib/api'
  import type { components } from '../lib/schema'

  type View = components['schemas']['ConfigView']
  type Draft = Record<string, string | number | boolean>
  type Input = { key: string; label: string; type: 'url' | 'text' | 'password' | 'number' | 'checkbox'; max?: number }
  type Server = components['schemas']['SABServerInfo']
  type Section = 'sabnzbd' | 'abook' | 'easynews' | 'providers'
  type Action = Section | 'unlock' | 'probe' | 'test' | 'discover' | 'abookAccount'
  type Notice = { text: string; error: boolean; section: Section | 'unlock' | 'discover' | 'abookAccount' }

  const { enabled, onSaved }: { enabled: boolean; onSaved: (restart: boolean) => void } = $props()

  const sabURLInput: Input = { key: 'url', label: 'SABnzbd URL', type: 'url' }
  const sabAddresses = [
    { url: 'http://sabnzbd:8080', label: 'Same Docker network' },
    { url: 'http://host.docker.internal:8080', label: 'Docker Desktop host' },
  ]
  const sabInputs: Input[] = [
    sabURLInput,
    { key: 'api_key', label: 'SABnzbd API key', type: 'password' },
  ]
  const abookKeyInput: Input = { key: 'api_key', label: 'abook.link API key', type: 'password' }
  const easynewsInputs: Input[] = [
    { key: 'username', label: 'Easynews username', type: 'text' },
    { key: 'password', label: 'Easynews password', type: 'password' },
  ]
  const providerInputs: Input[] = [
    { key: 'host', label: 'NNTP host', type: 'text' },
    { key: 'port', label: 'Port', type: 'number', max: 65535 },
    { key: 'tls', label: 'Use TLS', type: 'checkbox' },
    { key: 'connections', label: 'Connections', type: 'number' },
    { key: 'username', label: 'NNTP username', type: 'text' },
    { key: 'password', label: 'NNTP password', type: 'password' },
  ]
  const providerDefaults: Draft = { host: '', port: 563, tls: true, connections: 20, username: '', password: '' }
  const sourceNames: Record<string, string> = {
    default: 'Default', file: 'Config file', env: 'Environment', 'env-file': 'Environment file', flag: 'Command-line flag',
  }
  const controller = new AbortController()

  let keyInput = $state('')
  let setupKey = ''
  let keyField = $state<HTMLInputElement>()
  let lockButton = $state<HTMLButtonElement>()
  let view = $state<View | null>(null)
  let sabDraft = $state<Draft>({})
  let abookDraft = $state<Draft>({})
  let accountIdentification = $state('')
  let accountPassword = $state('')
  let accountBoardCount = $state(0)
  let easynewsDraft = $state<Draft>({})
  let providerDraft = $state<Draft>({})
  let provider = $state('')
  let newName = $state('')
  let discovered = $state<Server[] | null>(null)
  let selectedServer = $state('')
  let busy = $state('')
  let notice = $state<Notice | null>(null)

  const providers = $derived(Object.keys(view?.fields ?? {}).filter((path) => /^providers\.[^.]+\.name$/.test(path)).map((path) => path.split('.')[1]))
  const providerPrefix = $derived(`providers.${provider}`)
  const sabAddress = $derived(String(sabDraft.url ?? savedValue('sabnzbd', sabURLInput)).trim())
  const sabChanged = $derived(Object.keys(sabDraft).length > 0)
  const suggestedAddress = $derived(sabAddresses.some(({ url }) => url === sabAddress) ? sabAddress : '')

  onMount(() => { accountBoardCount = readAbookBoards().length })
  onDestroy(() => controller.abort())

  function setupRequest<T>(path: string, method = 'GET', body?: unknown) {
    const headers: Record<string, string> = { 'X-NZB-Scout-Setup-Key': setupKey }
    if (body !== undefined) headers['Content-Type'] = 'application/json'
    return request<T>(`/api/v1/setup${path}`, {
      method, headers, body: JSON.stringify(body), signal: controller.signal, cache: 'no-store', redirect: 'error',
    })
  }

  async function run(action: Action, work: () => Promise<void>) {
    if (busy) return
    busy = action
    notice = null
    try {
      await work()
    } catch (error) {
      if (!controller.signal.aborted) {
        const message = error instanceof Error ? error.message : 'Connection setup failed.'
        const text = message === "Use this app's origin to change application state."
          ? 'Set NZBSCOUT_SERVER_BASE_URL (YAML server.base_url) to the URL you open in your browser, then restart nzb-scout.'
          : message
        const section = action === 'test' || action === 'probe' ? 'sabnzbd' : action
        notice = { text, error: true, section }
      }
    } finally {
      busy = ''
    }
  }

  async function unlock(event: SubmitEvent) {
    event.preventDefault()
    if (!keyInput || busy) return
    await run('unlock', async () => {
      setupKey = keyInput
      keyInput = ''
      try {
        view = await setupRequest<View>('')
        selectProvider(providers.includes('primary') ? 'primary' : providers[0] ?? '')
      } catch (error) {
        setupKey = ''
        throw error
      }
    })
    await tick()
    if (view) lockButton?.focus()
  }

  async function lock() {
    setupKey = ''
    view = null
    sabDraft = {}
    abookDraft = {}
    accountIdentification = ''
    accountPassword = ''
    easynewsDraft = {}
    selectProvider('')
    discovered = null
    notice = null
    await tick()
    keyField?.focus()
  }

  function selectProvider(name: string) {
    provider = name
    newName = ''
    providerDraft = {}
    selectedServer = ''
  }

  function editable(prefix: string, key: string) {
    return view?.fields[`${prefix}.${key}`]?.editable ?? (prefix === 'providers.' && !view?.readOnly)
  }

  function savedValue(prefix: string, input: Input) {
    const field = view?.fields[`${prefix}.${input.key}`]
    if (input.type === 'password' || input.key === 'username' || field?.set !== undefined) return ''
    const fallback = prefix === 'providers.' ? providerDefaults[input.key] : ''
    return field && Object.hasOwn(field, 'pending') ? field.pending : field?.value ?? fallback
  }

  function update(draft: Draft, prefix: string, input: Input, value: string | number | boolean) {
    if (!editable(prefix, input.key)) return
    const saved = savedValue(prefix, input)
    if (prefix === 'sabnzbd') {
      if (input.key === 'url' && value !== (draft.url ?? saved)) delete draft.api_key
      if (notice?.section === 'sabnzbd') notice = null
    }
    if (value === saved) delete draft[input.key]
    else draft[input.key] = value
  }

  function formatted(value: unknown) {
    if (typeof value === 'boolean') return value ? 'On' : 'Off'
    return value === '' || value == null ? 'Empty' : String(value)
  }

  async function saveSection(event: SubmitEvent, section: Section) {
    event.preventDefault()
    const draft = { sabnzbd: sabDraft, abook: abookDraft, easynews: easynewsDraft, providers: providerDraft }[section]
    const providerName = provider || newName.trim()
    if (busy || !Object.keys(draft).length || (section === 'providers' && !providerName)) return
    if (section === 'providers' && !provider && providers.some((name) => name.toLowerCase() === providerName.toLowerCase())) {
      notice = { text: 'That provider name already exists. Select it to edit its settings.', error: true, section }
      return
    }
    await run(section, async () => {
      const patch = section === 'providers' ? { providers: [{ name: providerName, ...draft }] } : { [section]: draft }
      view = await setupRequest<View>('', 'PATCH', patch)
      if (section === 'sabnzbd') {
        sabDraft = {}
        discovered = null
        selectedServer = ''
      } else if (section === 'abook') abookDraft = {}
      else if (section === 'easynews') easynewsDraft = {}
      else selectProvider(providerName)
      notice = { text: view.restartRequired ? 'Connection settings saved. Restart nzb-scout to apply them.' : 'Connection settings saved.', error: false, section }
      onSaved(view.restartRequired)
    })
  }

  async function testAbookAccount(event: SubmitEvent) {
    event.preventDefault()
    if (busy || !accountIdentification.trim() || !accountPassword) return
    const credentials = { identification: accountIdentification.trim(), password: accountPassword }
    accountIdentification = ''
    accountPassword = ''
    await run('abookAccount', async () => {
      const { boards } = await setupRequest<components['schemas']['AbookForumAccountTest']>('/abook/account/test', 'POST', credentials)
      if (!saveAbookBoards(boards)) {
        notice = { text: 'Forum sign-in verified. This browser blocked storing boards for this tab.', error: true, section: 'abookAccount' }
        return
      }
      accountBoardCount = boards.length
      notice = {
        text: accountBoardCount ? 'Forum sign-in verified.' : 'Forum sign-in verified. No visible boards were returned.',
        error: false,
        section: 'abookAccount',
      }
    })
  }

  function clearAbookBoards() {
    if (!saveAbookBoards([])) {
      notice = { text: 'Could not clear the saved boards for this tab.', error: true, section: 'abookAccount' }
      return
    }
    accountBoardCount = 0
    notice = { text: 'Saved boards cleared.', error: false, section: 'abookAccount' }
  }

  async function probeSAB() {
    if (!sabAddress) return
    await run('probe', async () => {
      const result = await setupRequest<components['schemas']['EngineTest']>('/sab/probe', 'POST', { url: sabAddress })
      notice = {
        text: result.ok ? 'SABnzbd answered at this address. You can now test the API key.' : result.error ?? 'Could not find SABnzbd at this address.',
        error: !result.ok,
        section: 'sabnzbd',
      }
    })
  }

  async function testSAB() {
    await run('test', async () => {
      const draft = sabChanged ? { url: sabDraft.url, apiKey: sabDraft.api_key } : undefined
      const result = await setupRequest<components['schemas']['EngineTest']>('/sab/test', 'POST', draft)
      notice = { text: result.ok ? `SABnzbd API key verified in ${result.latencyMs} ms.` : (result.error ?? 'SABnzbd connection failed.'), error: !result.ok, section: 'sabnzbd' }
    })
  }

  async function discover() {
    await run('discover', async () => {
      discovered = null
      selectedServer = ''
      discovered = await setupRequest<Server[]>('/sab/servers')
      if (!discovered.length) notice = { text: 'SABnzbd has no servers to import.', error: false, section: 'discover' }
    })
  }

  function useDiscovered(index: string) {
    const server = index === '' ? undefined : discovered?.[Number(index)]
    if (!server) { selectedServer = ''; return }
    const name = server.name.trim().replace(/[^a-zA-Z0-9_-]+/g, '-')
    const match = providers.find((item) => item.toLowerCase() === name.toLowerCase())
    selectProvider(match ?? '')
    selectedServer = index
    newName = match ? '' : name
    const values = { host: server.host, port: server.port, tls: server.tls, connections: server.connections }
    for (const input of providerInputs) {
      const key = input.key as keyof typeof values
      if (Object.hasOwn(values, key)) update(providerDraft, providerPrefix, input, values[key])
    }
  }
</script>

{#snippet outcome(section: Notice['section'])}
  {#if notice?.section === section}<p class="setup-notice" class:failed={notice.error} role={notice.error ? 'alert' : 'status'}><EnvironmentText text={notice.text} /></p>{/if}
{/snippet}

{#snippet setupField(prefix: string, input: Input, draft: Draft)}
  {@const field = view?.fields[`${prefix}.${input.key}`]}
  {@const id = `setup-field-${prefix}-${input.key}`}
  {@const writeOnly = input.type === 'password' || field?.set !== undefined || input.key === 'username'}
  {@const value = draft[input.key] ?? savedValue(prefix, input)}
  <div class="setup-field">
    {#if editable(prefix, input.key)}
      <label for={id}>{input.label}</label>
      {#if input.type === 'checkbox'}
        <input {id} type="checkbox" checked={value === true} aria-describedby={`${id}-source`} onchange={(event) => update(draft, prefix, input, event.currentTarget.checked)} />
      {:else if input.type === 'number'}
        <input {id} type="number" value={String(value ?? '')} aria-describedby={`${id}-source`} min="1" max={input.max} required step="1" oninput={(event) => update(draft, prefix, input, event.currentTarget.valueAsNumber)} />
      {:else}
        <input {id} type={input.type} value={String(value ?? '')} aria-describedby={`${id}-source`} required={input.key === 'url' || input.key === 'host'} autocomplete={input.type === 'password' ? 'new-password' : 'off'} spellcheck={false} oninput={(event) => update(draft, prefix, input, event.currentTarget.value)} />
      {/if}
    {:else}
      <strong>{input.label}</strong>
      {#if !writeOnly}<span class="locked-value">{formatted(value)}</span>{/if}
    {/if}
    <div class="setup-source muted" id={`${id}-source`}>
      {#if field}<span>{sourceNames[field.source] ?? field.source}</span>{/if}
      {#if writeOnly}<span>{field?.set ? 'Credential set' : 'Credential empty'}</span>{/if}
      {#if field?.reason}<span>{field.reason}</span>{/if}
      {#if field?.pendingSet !== undefined}<span>{field.pendingSet ? 'Credential saved for restart' : 'Credential will be empty after restart'}</span>{/if}
      {#if field && !writeOnly && Object.hasOwn(field, 'pending')}
        <span>{field.value === undefined ? 'Saved for restart.' : `Active ${formatted(field.value)}. After restart ${formatted(field.pending)}.`}</span>
      {/if}
      {#if field && (!field.editable || field.set === false)}
        <div class="setup-location">
          <div>YAML {#if prefix.startsWith('providers.')}<code class="yaml-key">providers</code> entry named <code class="yaml-key">{prefix.slice(10)}</code>, key <code class="yaml-key">{input.key}</code>{:else}<code class="yaml-key">{prefix}.{input.key}</code>{/if}</div>
          {#if field.envVar}<div>Environment <code class="env-var">{field.envVar}</code></div>{/if}
          {#if field.envFileVar}<div>Secret file <code class="env-var">{field.envFileVar}</code></div>{/if}
        </div>
      {/if}
    </div>
  </div>
{/snippet}

<section class="setup-panel" aria-labelledby="setup-heading">
  <div class="setup-heading">
    <h2 id="setup-heading">Connection setup</h2>
    {#if !enabled}<span class="setup-state">Setup key required</span>{/if}
  </div>
  {#if !enabled}
    <p class="muted">Existing connections use your deployment settings. To edit connections here, configure an administrator setup key.</p>
    <details class="setup-instructions">
      <summary>Configure a setup key</summary>
      <p>Set a setup key in your deployment, then restart nzb-scout.</p>
      <ul>
        <li><code class="env-var">NZBSCOUT_SERVER_SETUP_KEY</code> holds the key.</li>
        <li><code class="env-var">NZBSCOUT_SERVER_SETUP_KEY_FILE</code> points to a mounted secret file.</li>
      </ul>
      <p><a href="https://github.com/jeeftor/nzb-scout/blob/master/docs/user-guide.md#connect-optional-services" target="_blank" rel="noreferrer">Open the connection setup guide</a></p>
    </details>
  {:else if !view}
    <p class="muted">Enter the setup key from your deployment to configure connections.</p>
    <form class="unlock-form" onsubmit={unlock}>
      <label for="connection-setup-key">Setup key</label>
      <div class="setup-actions">
        <input id="connection-setup-key" type="password" bind:this={keyField} bind:value={keyInput} required autocomplete="off" disabled={!!busy} />
        <button type="submit" class="button-action" disabled={!!busy}>{busy === 'unlock' ? 'Unlocking…' : 'Unlock setup'}</button>
      </div>
    </form>
    {@render outcome('unlock')}
  {:else}
    <div class="setup-actions setup-session">
      <p class="muted">{view.readOnly ? 'The config file is read-only.' : 'Changes take effect after you restart nzb-scout.'}</p>
      <button type="button" class="button-ghost" bind:this={lockButton} onclick={lock} disabled={!!busy}>Lock setup</button>
    </div>
    <form aria-labelledby="setup-sab-heading" onsubmit={(event) => saveSection(event, 'sabnzbd')}>
      <h3 id="setup-sab-heading">Connect SABnzbd</h3>
      {#if editable('sabnzbd', 'url')}
        <div class="setup-field suggested-address">
          <label for="setup-sab-address">Common SABnzbd addresses</label>
          <select id="setup-sab-address" value={suggestedAddress} disabled={!!busy} onchange={(event) => update(sabDraft, 'sabnzbd', sabURLInput, event.currentTarget.value)}>
            <option value="" disabled>Use a suggested address</option>
            {#each sabAddresses as { url, label }}
              <option value={url}>{label} ({url})</option>
            {/each}
          </select>
        </div>
      {/if}
      <fieldset class="setup-fields" disabled={!!busy}>
        {#each sabInputs as input (input.key)}{@render setupField('sabnzbd', input, sabDraft)}{/each}
      </fieldset>
      <div class="setup-actions">
        <button type="button" class="button-ghost" onclick={probeSAB} disabled={!!busy || !sabAddress}>Check address</button>
        <button type="button" class="button-ghost" onclick={testSAB} disabled={!!busy || !sabAddress}>{sabChanged ? 'Test connection' : 'Test saved connection'}</button>
        <button type="submit" class="button-action" disabled={!!busy || !sabChanged}>Save SABnzbd settings</button>
      </div>
      {@render outcome('sabnzbd')}
    </form>

    <details>
      <summary>abook.link catalogue</summary>
      <form aria-label="abook.link catalogue" onsubmit={(event) => saveSection(event, 'abook')}>
        <p class="muted">Enter a read-only developer key with catalogue access.</p>
        <fieldset class="setup-fields" disabled={!!busy}>
          {@render setupField('abook', abookKeyInput, abookDraft)}
        </fieldset>
        <button type="submit" class="button-action" disabled={!!busy || !Object.keys(abookDraft).length}>Save abook.link API key</button>
        {@render outcome('abook')}
      </form>
    </details>

    <details>
      <summary>abook.link forum account</summary>
      <form aria-label="abook.link forum account" autocomplete="off" onsubmit={testAbookAccount}>
        <p class="muted">Test your forum sign-in to load board names in the catalogue filters for this browser tab.</p>
        <fieldset class="setup-fields" disabled={!!busy}>
          <div class="setup-field">
            <label for="setup-abook-identification">Username or email</label>
            <input id="setup-abook-identification" bind:value={accountIdentification} maxlength="320" spellcheck={false} required />
          </div>
          <div class="setup-field">
            <label for="setup-abook-password">Forum password</label>
            <input id="setup-abook-password" type="password" bind:value={accountPassword} maxlength="1024" required />
          </div>
        </fieldset>
        <div class="setup-actions">
          <button type="submit" class="button-ghost" disabled={!!busy || !accountIdentification.trim() || !accountPassword}>{busy === 'abookAccount' ? 'Testing…' : 'Test forum sign-in'}</button>
          {#if accountBoardCount}
            <button type="button" class="button-ghost" onclick={clearAbookBoards} disabled={!!busy}>Clear saved boards</button>
          {/if}
        </div>
        {@render outcome('abookAccount')}
        {#if accountBoardCount}<p class="muted setup-hint">{accountBoardCount} {accountBoardCount === 1 ? 'board' : 'boards'} available for catalogue filters in this tab.</p>{/if}
      </form>
    </details>

    <details>
      <summary>Easynews search</summary>
      <form aria-label="Easynews search" onsubmit={(event) => saveSection(event, 'easynews')}>
        <fieldset class="setup-fields" disabled={!!busy}>
          {#each easynewsInputs as input (input.key)}{@render setupField('easynews', input, easynewsDraft)}{/each}
        </fieldset>
        <button type="submit" class="button-action" disabled={!!busy || !Object.keys(easynewsDraft).length}>Save Easynews settings</button>
        {@render outcome('easynews')}
      </form>
    </details>

    <details>
      <summary>NNTP providers</summary>
      <p class="muted">Add an NNTP provider for direct search or completeness checks. You can copy server details from SABnzbd and enter your credentials separately.</p>
      <div class="setup-actions">
        <button type="button" class="button-ghost" onclick={discover} disabled={!!busy || sabChanged}>Discover servers from SABnzbd</button>
      </div>
      {@render outcome('discover')}
      {#if discovered?.length}
        <div class="setup-field discovery">
          <label for="setup-discovered">SABnzbd server</label>
          <select id="setup-discovered" value={selectedServer} onchange={(event) => useDiscovered(event.currentTarget.value)} disabled={!!busy || !!view.readOnly}>
            <option value="">Choose a server</option>
            {#each discovered as server, index}<option value={String(index)}>{server.name} ({server.host})</option>{/each}
          </select>
        </div>
      {/if}
      <form aria-label="NNTP provider" onsubmit={(event) => saveSection(event, 'providers')}>
        <fieldset disabled={!!busy}>
          <div class="setup-field">
            <label for="setup-provider">Provider</label>
            <select id="setup-provider" value={provider} onchange={(event) => selectProvider(event.currentTarget.value)}>
              <option value="" disabled={!!view.readOnly}>Add provider</option>
              {#each providers as name (name)}<option value={name}>{name}</option>{/each}
            </select>
          </div>
          <div class="setup-fields">
            {#if !provider && !view.readOnly}
              <label class="setup-field" for="setup-provider-name">Provider name
                <input id="setup-provider-name" type="text" bind:value={newName} pattern="[a-zA-Z0-9_\-]+" title="Use letters, digits, underscores or hyphens." required autocomplete="off" />
              </label>
            {/if}
            {#if provider || !view.readOnly}
              {#each providerInputs as input (input.key)}{@render setupField(providerPrefix, input, providerDraft)}{/each}
            {/if}
          </div>
        </fieldset>
        <button type="submit" class="button-action" disabled={!!busy || !Object.keys(providerDraft).length}>Save NNTP provider</button>
        {@render outcome('providers')}
      </form>
      <p class="setup-hint muted">Choose your provider under Configuration to use it for direct search or completeness checks.</p>
    </details>
  {/if}
</section>

<style>
  .setup-panel { min-inline-size: 0; padding: clamp(14px, 2.4vw, 24px); margin-block-end: 16px; border: 1px solid var(--line); border-radius: var(--panel-radius); background: var(--petrol-raised); box-shadow: var(--shadow-panel); }
  .setup-heading { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: .375rem .75rem; margin-block-end: .75rem; }
  .setup-heading h2 { margin: 0; }
  .setup-state { padding: .2rem .55rem; border-radius: 2rem; background: var(--action-wash); color: var(--action); font-size: var(--t-small); font-weight: 600; }
  .setup-instructions summary { color: var(--action); }
  .setup-instructions ul { padding-inline-start: 1.25rem; margin: .5rem 0 .875rem; }
  .setup-instructions li + li { margin-block-start: .375rem; }
  .setup-panel h3 { margin-block-end: 12px; }
  .setup-panel p:last-child { margin-block-end: 0; }
  .setup-panel code { overflow-wrap: anywhere; }
  form { margin: 0; }
  fieldset { padding: 0; border: 0; min-inline-size: 0; margin: 0; }
  details { margin-block-start: 14px; padding-block-start: 6px; border-block-start: 1px solid var(--line); }
  details[open] { padding-block-end: 8px; }
  summary { min-block-size: 44px; cursor: pointer; align-content: center; font-weight: 650; }
  .setup-fields { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 210px), 1fr)); gap: 12px 16px; margin-block: 8px 14px; }
  .setup-field { display: grid; gap: 4px; min-inline-size: 0; align-content: start; overflow-wrap: anywhere; }
  .setup-field :is(input:not([type='checkbox']), select) { inline-size: 100%; }
  .setup-field input[type='checkbox'] { margin-block: 9px; }
  .suggested-address { max-inline-size: 27rem; margin-block-end: 12px; }
  .setup-actions { display: flex; flex-wrap: wrap; gap: 8px 10px; align-items: center; }
  .setup-actions input { flex: 0 1 17rem; min-inline-size: 0; max-inline-size: 100%; }
  .unlock-form label { display: block; margin-block-end: 4px; }
  .setup-session { margin-block-end: 14px; justify-content: space-between; }
  .setup-session p { margin: 0; }
  .setup-source { display: flex; gap: 2px 8px; flex-wrap: wrap; font-size: var(--t-small); }
  .setup-location { flex-basis: 100%; line-height: 1.55; }
  .locked-value { overflow-wrap: anywhere; }
  .discovery { margin-block: 12px; }
  .setup-hint, .setup-notice { margin-block-start: 12px; }
  .setup-notice { padding: 8px 12px; border-inline-start: 3px solid var(--action); background: var(--surface-subtle); }
  .failed { color: var(--signal-text); border-inline-start-color: var(--signal-text); }
</style>
