<script lang='ts'>
  import { onMount } from 'svelte'
  import EnvironmentText from './EnvironmentText.svelte'
  import { request } from '../lib/api'
  import { downloadClientName } from '../lib/download-client'
  import type { components } from '../lib/schema'

  type Config = components['schemas']['ConfigView']
  type Field = components['schemas']['ConfigField']
  type Capabilities = components['schemas']['Capabilities']
  type Provider = components['schemas']['ProviderInfo']
  type Archive = components['schemas']['HeaderArchiveInventory']
  type TaskState = 'Checking…' | 'Status unavailable' | 'Configured' | 'Setup key required' | 'Managed by deployment' | 'Restart required' | 'Needs attention'
  type Task = {
    name: string
    state: TaskState
    detail?: string
    link: string
    action: string
  }

  let { config, capabilities, easynewsAvailable, nzbkingAvailable }: {
    config?: Config | null
    capabilities?: Capabilities | null
    easynewsAvailable?: boolean | null
    nzbkingAvailable?: boolean | null
  } = $props()

  const connectionSettings = '/settings?section=connections'
  const searchSettings = '/settings?section=search'
  const directSettings = '/settings?section=directsearch#setting-engines.directsearch.groups'
  const restartSettings = '/settings?section=advanced#settings-server-restart'
  const guide = 'https://github.com/jeeftor/nzb-scout/blob/master/docs/user-guide.md'
  const connectionGuide = guide + '#connect-optional-services'
  const archiveGuide = guide + '#archive-headers'

  let providers = $state<Provider[] | null>()
  let archive = $state<Archive['state'] | null>()

  const fields = $derived(config?.fields ?? {})
  const easynewsFields = ['easynews.username', 'easynews.password']
  const easynewsEnabled = 'engines.easynews.enabled'
  const nzbkingFields = ['nzbking.username', 'nzbking.password']
  const nzbkingEnabled = 'engines.nzbking.enabled'
  const archiveFields = ['header_archive_dir', 'engines.directsearch.provider', 'engines.directsearch.groups']

  onMount(() => {
    const pending = new AbortController()
    const { signal } = pending
    void request<Provider[]>('/api/v1/providers', { signal })
      .then((items) => { if (!signal.aborted) providers = items })
      .catch(() => { if (!signal.aborted) providers = null })
    void request<Archive>('/api/v1/header-archive', { signal })
      .then(({ state }) => { if (!signal.aborted) archive = state })
      .catch(() => { if (!signal.aborted) archive = null })
    return () => pending.abort()
  })

  function isManaged(field?: Field) {
    return field?.source === 'env' || field?.source === 'env-file' || field?.source === 'flag'
  }

  function hasValue(field?: Field) {
    return field?.set === true || (typeof field?.value === 'string' && field.value.trim() !== '')
  }

  function hasPending(paths: string[]) {
    return paths.some((path) => fields[path] && (Object.hasOwn(fields[path], 'pending') || fields[path].pendingSet !== undefined))
  }

  function readStatus(status: undefined | null, link: string, action = 'Open Settings'): Omit<Task, 'name'> {
    return status === undefined ? { state: 'Checking…', link: '', action: '' } : {
      state: 'Status unavailable', detail: 'Could not load the current status.', link, action,
    }
  }

  function restart(detail: string): Omit<Task, 'name'> {
    return { state: 'Restart required', detail, link: restartSettings, action: 'Review restart' }
  }

  function connectionSetup(destination: string, keys: string[], detail: string): Omit<Task, 'name'> {
    const link = connectionSettings + '#' + destination
    if (!config) return readStatus(config, link)
    const missing = keys.filter((path) => !hasValue(fields[path]))
    const locked = missing.some((path) => isManaged(fields[path]))
      || (destination === 'sabnzbd-setup' && missing.includes('sabnzbd.url') && isManaged(fields['sabnzbd.api_key']))
    if (!config.setupEnabled || config.readOnly || locked) {
      const reason = config.readOnly ? 'The configuration file is read-only.'
        : locked ? 'The deployment controls required connection settings.'
          : 'Enable browser setup with an administrator setup key or configure the connection in your deployment.'
      const variables = missing.flatMap((path) => fields[path]?.envVar ?? []).join(', ')
      return {
        state: 'Managed by deployment', detail: variables ? `${reason} Settings include ${variables}.` : reason,
        link: connectionGuide, action: 'Read connection setup guide',
      }
    }
    return { state: 'Setup key required', detail, link, action: 'Open connection setup' }
  }

  const sab = $derived.by((): Task => {
    const nzbget = capabilities?.downloadClient === 'nzbget'
    const client = downloadClientName(capabilities?.downloadClient)
    const sabFields = nzbget ? ['nzbget.url', 'nzbget.username', 'nzbget.password'] : ['sabnzbd.url', 'sabnzbd.api_key']
    const name = `Send to ${client}`
    const link = '/settings?section=downloads#settings-sabnzbd'
    if (hasPending(['download_client', ...sabFields])) return { name, ...restart(`Saved ${client} changes take effect after restart.`) }
    if (!capabilities) return { name, ...readStatus(capabilities, link, 'Open Downloads') }
    if (capabilities.sabConfigured) return { name, state: 'Configured', link, action: 'Verify in Downloads' }
    return { name, ...connectionSetup(nzbget ? 'nzbget-setup' : 'sabnzbd-setup', sabFields, `Connect ${client} to queue NZBs. You can also download an NZB from Search.`) }
  })

  const easynews = $derived.by((): Task => {
    const name = 'Search Easynews'
    const link = searchSettings + '#settings-engine-easynews'
    if (hasPending([easynewsEnabled, ...easynewsFields])) return { name, ...restart('Saved Easynews changes take effect after restart.') }
    if (easynewsAvailable == null) return { name, ...readStatus(easynewsAvailable, link) }
    if (easynewsAvailable) return { name, state: 'Configured', link, action: 'Open Easynews test' }
    if (fields[easynewsEnabled]?.value === false && easynewsFields.every((path) => hasValue(fields[path]))) {
      return config?.readOnly || isManaged(fields[easynewsEnabled]) ? {
        name, state: 'Managed by deployment', detail: 'Enable Easynews in your deployment to use its configured account.',
        link: connectionGuide, action: 'Read connection setup guide',
      } : {
        name, state: 'Needs attention', detail: 'Account credentials are configured. Enable the Easynews engine to search.',
        link: searchSettings + '#setting-engines.easynews.enabled', action: 'Open Easynews settings',
      }
    }
    return { name, ...connectionSetup('easynews-setup', easynewsFields, 'Add your Easynews account to use it as a search engine.') }
  })

  const nzbking = $derived.by((): Task => {
    const name = 'Search NZBKing'
    const link = searchSettings + '#settings-engine-nzbking'
    if (hasPending([nzbkingEnabled, ...nzbkingFields])) return { name, ...restart('Saved NZBKing changes take effect after restart.') }
    if (nzbkingAvailable == null) return { name, ...readStatus(nzbkingAvailable, link) }
    if (nzbkingAvailable) return { name, state: 'Configured', link, action: 'Open NZBKing test' }
    if (fields[nzbkingEnabled]?.value === false && nzbkingFields.every((path) => hasValue(fields[path]))) {
      return config?.readOnly || isManaged(fields[nzbkingEnabled]) ? {
        name, state: 'Managed by deployment', detail: 'Enable NZBKing in your deployment to use its configured account.',
        link: connectionGuide, action: 'Read connection setup guide',
      } : {
        name, state: 'Needs attention', detail: 'Account credentials are configured. Enable the NZBKing engine to search.',
        link: searchSettings + '#setting-engines.nzbking.enabled', action: 'Open NZBKing settings',
      }
    }
    return { name, ...connectionSetup('nzbking-setup', nzbkingFields, 'Add your NZBKing account to use it as a search engine.') }
  })

  const nntp = $derived.by((): Task => {
    const name = 'Connect a Usenet provider'
    const link = connectionSettings + '#settings-providers'
    const paths = Object.keys(fields).filter((path) => path.startsWith('providers.'))
    if (hasPending(paths)) return { name, ...restart('Saved provider changes take effect after restart.') }
    if (!providers) return { name, ...readStatus(providers, link) }
    if (providers.some(({ disabledReason, host }) => host && !disabledReason)) return {
      name, state: 'Configured', link, action: 'Open provider tests',
    }
    return { name, ...connectionSetup('nntp-setup', [], 'Add an NNTP provider for article availability checks and Direct search.') }
  })

  const headerArchive = $derived.by((): Task => {
    const name = 'Archive headers'
    if (hasPending(archiveFields)) return { name, ...restart('Saved archive settings take effect after restart.') }
    if (!archive) return { name, ...readStatus(archive, '/headers', 'Open Headers') }
    if (archive === 'disabled') return {
      name, state: 'Managed by deployment', detail: 'Set NZBSCOUT_HEADER_ARCHIVE_DIR to an archive mount with a marker file, then restart.',
      link: archiveGuide, action: 'Read archive setup guide',
    }
    if (archive === 'unavailable') return {
      name, state: 'Needs attention', detail: 'Check that the archive mount and marker file are available.',
      link: '/headers', action: 'Open Headers status',
    }
    if (config == null) return { name, ...readStatus(config, '/headers', 'Open Headers') }
    if (!providers) return { name, ...readStatus(providers, '/headers', 'Open Headers') }
    const provider = fields['engines.directsearch.provider']?.value
    const groups = fields['engines.directsearch.groups']?.value
    if (typeof provider !== 'string' || !providers.some(({ name, disabledReason, host }) =>
      host && !disabledReason && name.toLowerCase() === provider.trim().toLowerCase()) || !Array.isArray(groups) || !groups.length) {
      return {
        name, state: 'Needs attention', detail: 'The archive mount is ready. Choose a configured provider and at least one Direct search group.',
        link: directSettings, action: 'Open Direct search settings',
      }
    }
    return { name, state: 'Configured', link: '/headers', action: 'Open Headers' }
  })

  const tasks = $derived([sab, easynews, nzbking, nntp, headerArchive])
  const configured = $derived(tasks.filter((task) => task.state === 'Configured'))
  const remaining = $derived(tasks.filter((task) => task.state !== 'Configured'))
  const showSharedRestart = $derived(config?.restartRequired && (
    !tasks.some(({ state }) => state === 'Restart required') || tasks.some(({ state }) => state === 'Setup key required')
  ))
</script>

<section class="setup-checklist" aria-labelledby="optional-setup">
  <h2 id="optional-setup">Optional setup</h2>
  {#if showSharedRestart}
    <p class="restart-note">
      Some saved settings await restart.
      {#if config?.setupEnabled}Saved credential changes may also be waiting for restart. Unlock Connection setup to review them.{/if}
      <a href={restartSettings}>Review restart</a>
    </p>
  {/if}
  {#if remaining.length}
    <ul class="tasks" aria-label="Setup tasks">
      {#each remaining as task (task.name)}
        <li>
          <div class="task-title"><h3>{task.name}</h3><span class="status-pill" class:is-degraded={task.state === 'Needs attention' || task.state === 'Status unavailable'}>{task.state}</span></div>
          {#if task.detail}<p class="muted"><EnvironmentText text={task.detail} /></p>{/if}
          {#if task.link}<a href={task.link}>{task.action}</a>{/if}
        </li>
      {/each}
    </ul>
  {/if}
  {#if configured.length}
    <h3>Configured</h3>
    <ul class="configured">
      {#each configured as task (task.name)}
        <li><strong>{task.name}</strong> <a href={task.link}>{task.action}</a></li>
      {/each}
    </ul>
  {/if}
</section>

<style>
  .setup-checklist { padding: 1rem; border: 1px solid var(--line); border-radius: var(--panel-radius); background: var(--petrol-raised); }
  h2, h3, p { margin: 0; }
  h2 { margin-block-end: .625rem; }
  .tasks, .configured { list-style: none; padding: 0; margin: 0; }
  .tasks li { display: grid; gap: .375rem; overflow-wrap: anywhere; border-block-start: 1px solid var(--line); padding-block: .75rem; }
  .tasks a { justify-self: start; }
  .task-title, .configured li { display: flex; gap: .375rem .75rem; align-items: baseline; flex-wrap: wrap; }
  .configured li + li { margin-block-start: .375rem; }
  .configured { margin-block-start: .5rem; }
  .restart-note { margin-block-end: .75rem; }
</style>
