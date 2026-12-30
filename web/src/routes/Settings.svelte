<script lang="ts">
  import EnvironmentText from '../components/EnvironmentText.svelte'
  import { onMount, tick } from 'svelte'
  import { SvelteSet } from 'svelte/reactivity'
  import AbookConnection from '../components/AbookConnection.svelte'
  import ConnectionSetup from '../components/ConnectionSetup.svelte'
  import DirectGroups from '../components/DirectGroups.svelte'
  import { request } from '../lib/api'
  import { sabCategoryChoices } from '../lib/sabCategories'
  import { downloadClientName } from '../lib/download-client'
  import type { components, paths } from '../lib/schema'

  type Value = string | number | boolean | string[] | null
  type Field = components['schemas']['ConfigField']
  type ConfigView = components['schemas']['ConfigView']
  type Engine = components['schemas']['EngineInfo']
  type Provider = components['schemas']['ProviderInfo']
  type Capabilities = components['schemas']['Capabilities']
  type Version = paths['/version']['get']['responses'][200]['content']['application/json']
  type EngineTest = components['schemas']['EngineTest']
  type TestState = { running: boolean; text: string; failed: boolean }
  type TestTarget = 'engines' | 'providers'
  type Section = 'connections' | 'downloads' | 'search' | 'directsearch' | 'advanced' | 'shortcuts'

  const { version }: { version: Version | null | undefined } = $props()
  const buildCommit = $derived(version?.commit === 'unknown' ? '' : version?.commit?.slice(0, 12))
  const buildDate = $derived(version?.buildDate === 'unknown' ? '' : version?.buildDate)

  const setupDestinations = { 'sabnzbd-setup': 'sabnzbd', 'nzbget-setup': 'nzbget', 'abook-setup': 'abook', 'easynews-setup': 'easynews', 'nzbking-setup': 'nzbking', 'nntp-setup': 'providers' } as const
  const sectionTargets = new Set(['abook-link', 'settings-providers', 'settings-engine-easynews', 'settings-engine-nzbking', 'settings-sabnzbd', 'settings-server-restart'])

  const sourceLabels: Record<string, string> = {
    default: 'Default', file: 'Config file', env: 'Environment', 'env-file': 'Environment file', flag: 'Command-line flag',
  }
  const engineLabels: Record<string, string> = {
    easynews: 'Easynews', nzbindex: 'NZBIndex', binsearch: 'BinSearch', nzbking: 'NZBKing', directsearch: 'Direct search',
  }
  const engineStageLabels: Record<string, string> = { first: 'Search first', next: 'Search next', last: 'Search last' }
  const sections: { key: Section; label: string }[] = [
    { key: 'connections', label: 'Connections' },
    { key: 'downloads', label: 'Downloads' },
    { key: 'search', label: 'Search & engines' },
    { key: 'directsearch', label: 'Direct search' },
    { key: 'advanced', label: 'Advanced' },
    { key: 'shortcuts', label: 'Shortcuts' },
  ]
  const configGroups: { key: string; label: string; section: Section }[] = [
    { key: 'download_client', label: 'Download client', section: 'downloads' },
    { key: 'sabnzbd', label: 'SABnzbd', section: 'downloads' },
    { key: 'nzbget', label: 'NZBGet', section: 'downloads' },
    { key: 'providers', label: 'Providers', section: 'connections' },
    { key: 'easynews', label: 'Easynews credentials', section: 'connections' },
    { key: 'nzbking', label: 'NZBKing credentials', section: 'connections' },
    { key: 'search', label: 'Search', section: 'search' },
    { key: 'engines', label: 'Engines', section: 'search' },
    { key: 'check', label: 'Completeness checks', section: 'search' },
    { key: 'directsearch', label: 'Direct search', section: 'directsearch' },
    { key: 'direct-tuning', label: 'Advanced tuning', section: 'directsearch' },
    { key: 'log', label: 'Logging', section: 'advanced' },
    { key: 'history', label: 'History', section: 'advanced' },
    { key: 'server', label: 'Server', section: 'advanced' },
    { key: 'data_dir', label: 'Storage', section: 'advanced' },
  ]
  const directFields = new Set(['provider', 'hours_back', 'hours_forward', 'step', 'connections', 'first_group_only', 'groups'])
  const directGroupsPath = 'engines.directsearch.groups'
  const directProviderPath = 'engines.directsearch.provider'
  const archiveSchedulePath = 'header_archive_schedule'
  const archiveTimePath = 'header_archive_schedule_time'
  const archiveTimezonePath = 'header_archive_schedule_timezone'
  const archiveWeekdayPath = 'header_archive_schedule_weekday'
  const calendarScheduleFields = [archiveWeekdayPath, archiveTimePath, archiveTimezonePath]
  const weekdays = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']
  const directPrimary = [directGroupsPath, directProviderPath, 'engines.directsearch.enabled', archiveSchedulePath, ...calendarScheduleFields]
  const archiveScheduleLabels: Record<string, string> = {
    off: 'Off',
    '30m': 'Every 30 minutes',
    nightly: 'Nightly',
    weekly: 'Weekly',
  }
  const directLabels: Record<string, string | undefined> = {
    groups: 'Search groups',
    provider: 'NNTP provider',
    hours_back: 'Hours before post date',
    hours_forward: 'Hours after post date',
    enabled: 'Enable Direct search',
    step: 'Headers per batch',
    connections: 'Parallel connections',
    first_group_only: 'First available group only',
    timeout: 'Scan timeout',
  }
  const settingHelp: Record<string, string | undefined> = {
    'search.concurrency': 'Maximum number of engines that can run at once in the same search stage.',
    'search.first_hit': 'Stop when an engine finds a result. Turn this off to let every selected engine finish.',
    'engines.enabled': 'Make this engine available for new searches.',
    'engines.stage': 'Choose when this engine searches. Engines in the same stage can run together.',
    'engines.timeout': 'Time allowed for this engine to finish a search. Use a duration such as 30s or 10m.',
    [archiveSchedulePath]: 'Save new article positions after the latest saved batch in each group. Archive a batch manually before enabling this schedule.',
    [directGroupsPath]: 'Default newsgroups for Direct search. You can override them on the Search page.',
    'engines.directsearch.provider': 'Choose an NNTP provider from Connections. The hostname identifies which server the name refers to.',
    'engines.directsearch.hours_back': 'How many hours to scan before the post date or time you enter.',
    'engines.directsearch.hours_forward': 'How many hours to scan after the post time. With a date alone, count forward from the end of that day.',
    'engines.directsearch.step': 'Maximum number of article headers requested in one scan batch.',
    'engines.directsearch.connections': 'Maximum parallel connections for one Direct search, within the provider’s connection limit.',
    'engines.directsearch.first_group_only': 'Search only the first group your provider carries, even if it contains no match.',
    'check.sample_pct': 'Percentage of articles to sample in addition to the PAR2 index articles.',
    'check.sample_min': 'Minimum number of articles to sample in addition to the PAR2 index articles, when available.',
    'check.providers': 'Provider names to check article availability against. Separate names with commas.',
    'providers.port': 'NNTP port supplied by your provider. Encrypted NNTP commonly uses port 563.',
    'providers.tls': 'Encrypt and verify the connection to this NNTP server.',
    'providers.connections': 'The connection limit shared by searches, article checks, and connection tests for this provider.',
    'sabnzbd.category': 'Default category for sends. Leave blank to use SABnzbd’s default. The Send drawer uses SABnzbd’s default when the visibility list hides this category.',
    'sabnzbd.priority': 'Queue priority used when you choose Default in Send to SABnzbd.',
    'download_client': 'Where Send adds NZBs. Restart nzb-scout after changing it.',
    'nzbget.category': 'Default category for sends. Leave blank to send without a category.',
    'nzbget.priority': 'Queue priority used when you choose Default in Send to NZBGet.',
    'nzbget.timeout': 'Time allowed for a NZBGet request. Use a duration such as 15s.',
    'sabnzbd.timeout': 'Time allowed for a SABnzbd request. Use a duration such as 15s.',
    'history.retention': 'How long to keep finished searches and their cached NZBs. For example, 2160h is 90 days.',
    'log.level': 'Minimum severity to log. Debug includes more detail than Info.',
    'log.format': 'Write structured JSON logs or plain text for reading in a terminal.',
    'server.listen': 'Address and port the nzb-scout server listens on.',
    'server.base_url': 'The address you open in the browser. Used for share links, the userscript, and origin checks.',
    'server.setup_key': 'Key that authorizes changing connections through Settings.',
    'server.trusted_user_headers': 'Reverse proxy headers checked to identify who started a search.',
    'data_dir': 'Location of the search history database and NZB cache.',
    'header_archive_dir': 'Directory for compressed header batches. Set it in your deployment and restart nzb-scout to enable archive writes.',
  }
  const priorityNames: Record<number, string> = { [-100]: 'Default', [-2]: 'Paused', [-1]: 'Low', 0: 'Normal', 1: 'High', 2: 'Force' }

  let view = $state<ConfigView | null>(null)
  // Live categories come from the client that is running, not from an unsaved choice.
  const activeClient = $derived(view?.fields.download_client?.value === 'nzbget' ? 'nzbget' : 'sabnzbd')
  const clientName = $derived(downloadClientName(activeClient))
  const visibleCategoriesPath = $derived(`${activeClient}.visible_categories`)
  const boardMappingsPath = $derived(`${activeClient}.abook_category_mappings`)
  let section = $state<Section>(sectionFromURL())
  let connectionSetup = $state<ReturnType<typeof ConnectionSetup>>()
  let settingSearch = $state('')
  let drafts = $state<Record<string, Value>>({})
  const dirty = $derived(Object.keys(drafts).length > 0)
  const connectionDirty = $derived(connectionSetup?.hasUnsavedChanges() ?? false)
  const restartBlocked = $derived(dirty || connectionDirty)
  let groupInput = $state('')
  let boardInput = $state('')
  let boardCategory = $state('')
  const boardSlug = $derived(boardInput.trim())
  const expandedHelp = new SvelteSet<string>()
  let configError = $state('')
  let saveStatus = $state('')
  let saving = $state(false)
  let engines = $state<Engine[] | null>(null)
  let providers = $state<Provider[] | null>(null)
  let sabConfigured = $state<boolean>()
  let categories = $state<string[] | null>(null)
  const liveCategories = $derived(sabCategoryChoices(categories ?? []))
  const mappingCategories = $derived.by(() => {
    const field = view?.fields[visibleCategoriesPath]
    const selected = field && editValue(visibleCategoriesPath, field)
    return Array.isArray(selected) && selected.length
      ? liveCategories.filter((category) => selected.includes(category))
      : liveCategories
  })
  let engineError = $state('')
  let providerError = $state('')
  let categoryError = $state('')
  const pending = new AbortController()
  let statusRequest = new AbortController()
  let abookStatusRevision = $state(0)
  let testState = $state<Record<TestTarget, Record<string, TestState>>>({ engines: {}, providers: {} })
  let shortcutStatus = $state('')
  type RestartRun = { provider?: string; group?: string; state?: string }
  let restartState = $state<'idle' | 'confirm' | 'confirm-archive' | 'restarting'>('idle')
  let restartBusy = $state(false)
  let restartAction = $state<HTMLButtonElement>()
  let restartConfirmation = $state<HTMLButtonElement>()
  let restartRun = $state<RestartRun | null>(null)
  let restartError = $state('')
  let origin = $state('')
  let now = $state(new Date())
  const browserTimezone = Intl.DateTimeFormat().resolvedOptions().timeZone

  const groups = $derived.by(() => {
    const grouped = new Map<string, Array<[string, Field]>>()
    for (const [path, field] of Object.entries(view?.fields ?? {})) {
      if (path === 'header_index_auto_import') continue
      const [name, item, key] = path.split('.')
      if (name === 'engines' && item !== 'directsearch' && directFields.has(key)) continue
      let group = name === 'header_archive_dir' ? 'data_dir' : name
      if (path === archiveSchedulePath || calendarScheduleFields.includes(path)) group = 'directsearch'
      if (name === 'engines' && item === 'directsearch' && key !== 'stage') {
        group = directPrimary.includes(path) ? 'directsearch' : 'direct-tuning'
      }
      const fields = grouped.get(group) ?? []
      fields.push([path, field])
      grouped.set(group, fields)
    }
    const clientField = view?.fields.download_client
    const chosen = clientField ? editValue('download_client', clientField) : 'sabnzbd'
    const hidden = chosen === 'nzbget' ? 'sabnzbd' : 'nzbget'
    return configGroups.flatMap((group) => {
      // Show only the chosen client's settings, unless a search asks for the other.
      if (group.key === hidden && !settingSearch.trim()) return []
      const fields = grouped.get(group.key)
      if (group.key === 'directsearch') {
        fields?.sort(([left], [right]) => directPrimary.indexOf(left) - directPrimary.indexOf(right))
      }
      return fields ? [{ ...group, fields }] : []
    })
  })
  const searchWords = $derived(settingTerms(settingSearch).split(/\s+/).filter(Boolean))
  const filtering = $derived(searchWords.length > 0)
  const restartMatches = $derived(filtering && searchWords.every((word) => 'restart server'.includes(word)))
  const shortcutsMatches = $derived(filtering && searchWords.every((word) => (
    'shortcuts nzb scout bookmarklet register nzblnk handler browser search url api search url copy'.includes(word)
  )))
  const showShortcuts = $derived(filtering ? shortcutsMatches : section === 'shortcuts')
  const showRestartPanel = $derived(filtering ? restartMatches : section === 'advanced')
  const showRestartShortcut = $derived(view?.restartRequired === true && !showRestartPanel)
  const abookConnectionMatches = $derived(filtering && searchWords.every((word) => (
    'abook link catalogue developer key api key nzbscout abook api key file'.includes(word)
  )))
  const directProvider = $derived.by(() => {
    const field = view?.fields[directProviderPath]
    const selected = field && editValue(directProviderPath, field)
    if (typeof selected !== 'string') return undefined
    return providers?.find(({ name }) => name.toLowerCase() === selected.trim().toLowerCase())
  })
  const directGroups = $derived.by(() => {
    const field = view?.fields[directGroupsPath]
    const value = field ? editValue(directGroupsPath, field) : null
    if (Array.isArray(value)) return value.map(String).map((item) => item.trim()).filter(Boolean)
    return typeof value === 'string' ? splitList(value) : []
  })
  const groupProviderProblem = $derived(
    providerError || (providers
      ? directProvider?.disabledReason || (directProvider ? '' : 'Choose a configured NNTP provider to check group coverage.')
      : 'Loading NNTP providers…'),
  )
  const archiveSchedule = $derived.by(() => {
    const field = view?.fields[archiveSchedulePath]
    return field ? editValue(archiveSchedulePath, field) : 'off'
  })
  const visibleGroups = $derived.by(() => {
    return groups.flatMap((group) => {
      if (!filtering && group.section !== section) return []
      const matches = filtering ? new Set(group.fields.filter(([path, field]) => {
        const context = group.key === 'direct-tuning' ? 'Direct search' : ''
        const terms = settingTerms(`${path} ${displayName(path)} ${group.label} ${context} ${field.envVar ?? ''} ${field.envFileVar ?? ''}`)
        return searchWords.every((word) => terms.includes(word))
      }).map(([path]) => path)) : null
      const scheduleMatches = matches && [archiveSchedulePath, ...calendarScheduleFields].some((path) => matches.has(path))
      const fields = group.fields.filter(([path]) => {
        if (!filtering && path.startsWith('engines.') && path.endsWith('.stage')) return false
        if (path === archiveSchedulePath && scheduleMatches) return true
        if (path === archiveWeekdayPath && archiveSchedule !== 'weekly') return false
        if (calendarScheduleFields.includes(path)) {
          if (archiveSchedule !== 'weekly' && archiveSchedule !== 'nightly') return false
          if (scheduleMatches) return true
        }
        return !matches || matches.has(path)
      })
      return fields.length ? [{ ...group, fields }] : []
    })
  })
  const appBase = $derived(shareBase(view?.fields['server.base_url']?.value, origin))
  const browserExample = $derived(`${appBase}/search?header=EXAMPLE123`)
  const apiExample = $derived(`${appBase}/api/v1/search?header=EXAMPLE123`)
  const bookmarklet = $derived(makeBookmarklet(appBase))

  onMount(() => {
    origin = window.location.origin
    void loadConfigForPage()
    void loadConnectionStatus()
    const onHistoryChange = () => {
      section = sectionFromURL()
      settingSearch = ''
      void focusURLTarget()
    }
    window.addEventListener('popstate', onHistoryChange)
    const clock = setInterval(() => { now = new Date() }, 1000)
    return () => {
      window.removeEventListener('popstate', onHistoryChange)
      clearInterval(clock)
      pending.abort()
      statusRequest.abort()
    }
  })

  $effect(() => {
    if (!dirty) return
    const warnBeforeLeaving = (event: BeforeUnloadEvent) => {
      event.preventDefault()
      event.returnValue = true
    }
    window.addEventListener('beforeunload', warnBeforeLeaving)
    return () => window.removeEventListener('beforeunload', warnBeforeLeaving)
  })

  async function loadConnectionStatus() {
    statusRequest.abort()
    statusRequest = new AbortController()
    const { signal } = statusRequest
    engineError = ''
    providerError = ''
    engines = null
    providers = null
    testState = { engines: {}, providers: {} }
    await Promise.all([
      request<Engine[]>('/api/v1/engines', { signal }).then((items) => {
        if (!signal.aborted) {
          engines = [...items].sort((left, right) => left.order - right.order)
          if (window.location.hash.startsWith('#settings-engine-')) void focusURLTarget()
        }
      }).catch(() => { if (!signal.aborted) engineError = 'Could not load search engines.' }),
      request<Provider[]>('/api/v1/providers', { signal }).then((items) => {
        if (!signal.aborted) providers = items
      }).catch(() => { if (!signal.aborted) providerError = 'Could not load providers.' }),
      loadSAB(),
    ])
  }

  async function loadSAB() {
    const { signal } = statusRequest
    if (signal.aborted) return
    categoryError = ''
    sabConfigured = undefined
    categories = null
    try {
      const capabilities = await request<Capabilities>('/api/v1/capabilities', { signal })
      if (signal.aborted) return
      sabConfigured = capabilities.sabConfigured
      if (sabConfigured) {
        const items = await request<string[]>('/api/v1/sab/categories', { signal })
        if (!signal.aborted) categories = items
      }
    } catch (error) {
      if (signal.aborted) return
      categoryError = sabConfigured && error instanceof Error
        ? error.message
        : `Could not check the ${clientName} connection.`
    }
  }

  async function loadConfigForPage() {
    const { signal } = pending
    await loadConfig(signal)
    if (!signal.aborted && view && !configError) await focusURLTarget()
  }

  async function loadConfig(signal?: AbortSignal) {
    configError = ''
    try {
      view = await request<ConfigView>('/api/v1/config', { signal })
    } catch {
      if (!signal?.aborted) configError = 'Could not load the configuration.'
    }
  }

  function formatValue(value: unknown, empty = 'Empty') {
    if (value === null || value === undefined || value === '') return empty
    if (Array.isArray(value)) return value.length ? value.join(', ') : empty
    if (typeof value === 'boolean') return value ? 'On' : 'Off'
    return String(value)
  }

  function archiveClock(value: unknown) {
    if (typeof value !== 'string' || !value) return ''
    try {
      return new Intl.DateTimeFormat(undefined, {
        timeZone: value,
        hour: 'numeric',
        minute: '2-digit',
        timeZoneName: 'short',
      }).format(now)
    } catch {
      return ''
    }
  }

  function displayName(path: string) {
    if (path === 'sabnzbd.api_key') return 'API key'
    if (path === 'sabnzbd.url' || path === 'nzbget.url') return 'URL'
    if (path === 'download_client') return 'Download client'
    if (path === boardMappingsPath) return 'abook.link board mappings'
    if (path === 'search.first_hit') return 'Stop at first hit'
    if (path === 'data_dir') return 'Data directory'
    if (path === 'header_archive_dir') return 'Header archive directory'
    if (path === archiveTimePath) return 'Run time'
    if (path === archiveTimezonePath) return 'Time zone'
    if (path === archiveWeekdayPath) return 'Run day'
    const parts = path.split('.')
    const name = parts[parts.length - 1]
    const label = name.replaceAll('_', ' ')
    if (parts[0] === 'engines' && name === 'stage') return `${engineLabels[parts[1]] ?? parts[1]} search stage`
    if (parts[0] === 'engines' && parts[1] === 'directsearch') return directLabels[name] ?? `Direct search ${label}`
    if (parts.length === 3) return `${engineLabels[parts[1]] ?? parts[1]} ${label}`
    return label.charAt(0).toUpperCase() + label.slice(1)
  }

  function settingTerms(value: string) {
    return value.toLowerCase().replace(/[._-]/g, ' ')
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

  function sectionFromURL(): Section {
    const url = new URL(window.location.href)
    const requested = url.searchParams.get('section')
    const fragment = url.hash.slice(1)
    if (['abook-link', 'connection-setup', 'setup-heading'].includes(fragment) || Object.hasOwn(setupDestinations, fragment)) {
      return 'connections'
    }
    return sections.find(({ key }) => key === requested)?.key ?? 'connections'
  }

  function selectSection(next: Section, fragment = '') {
    const url = new URL(window.location.href)
    url.searchParams.set('section', next)
    url.hash = fragment
    if (url.href !== window.location.href) history.pushState(null, '', url)
    section = next
    settingSearch = ''
  }

  function engineConfigPath(engine: Engine) {
    return `engines.${engine.name}.enabled`
  }

  function engineConfigSection(engine: Engine): Section {
    return engine.name === 'directsearch' ? 'directsearch' : 'search'
  }

  async function openEngineConfig(event: MouseEvent, engine: Engine) {
    if (event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return
    event.preventDefault()
    selectSection(engineConfigSection(engine), `setting-${engineConfigPath(engine)}`)
    await focusURLTarget()
  }

  async function focusURLTarget() {
    await tick()
    const fragment = window.location.hash.slice(1)
    if (fragment === 'connection-setup' || fragment === 'setup-heading') {
      connectionSetup?.focusSetup()
      return
    }
    if (Object.hasOwn(setupDestinations, fragment)) {
      connectionSetup?.focusSetup(setupDestinations[fragment as keyof typeof setupDestinations])
      return
    }
    if (!fragment.startsWith('setting-engines.') && !sectionTargets.has(fragment)) return
    const target = document.getElementById(fragment)
    if (!target) return
    const disclosure = target.closest('details')
    if (disclosure) disclosure.open = true
    target.focus({ preventScroll: true })
    target.scrollIntoView({ block: 'center' })
  }

  async function openConnections() {
    selectSection('connections', activeClient === 'nzbget' ? 'nzbget-setup' : 'sabnzbd-setup')
    await focusURLTarget()
  }

  async function openAbookSetup(event: MouseEvent) {
    if (event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return
    event.preventDefault()
    selectSection('connections', 'abook-setup')
    await focusURLTarget()
  }

  async function reviewConnectionDrafts() {
    selectSection('connections', 'connection-setup')
    await focusURLTarget()
  }

  async function openRestartPanel() {
    selectSection('advanced')
    await tick()
    const heading = document.getElementById('settings-server-restart')
    heading?.scrollIntoView({ block: 'center' })
    heading?.focus({ preventScroll: true })
  }

  function splitList(value: string) {
    return value.split(',').map((item) => item.trim()).filter(Boolean)
  }

  function discard() {
    drafts = {}
    groupInput = ''
    boardInput = ''
    boardCategory = ''
    configError = ''
  }

  function addBoardMapping(field: Field, mappings: string[]) {
    const existing = mappings.filter((rule) => !rule.startsWith(boardSlug + '='))
    edit(boardMappingsPath, field, [...existing, boardSlug + '=' + boardCategory])
    boardInput = ''
    boardCategory = ''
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
    if (saving || !dirty) return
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
    const { signal } = statusRequest
    testState[target][name] = { running: true, text: 'Testing…', failed: false }
    try {
      const reply = await request<EngineTest>(`/api/v1/${target}/${encodeURIComponent(name)}/test`, {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(target === 'providers' ? { group: directGroups[0] } : {}), signal,
      })
      if (signal.aborted) return
      const detail = reply.overview ? ` · overview: ${reply.overview}` : reply.overviewError ? ' · overview probe failed' : ''
      testState[target][name] = {
        running: false, text: reply.ok ? `${target === 'engines' ? 'Test passed' : 'Connected'} in ${reply.latencyMs} ms${detail}` : (reply.error ?? 'Test failed'), failed: !reply.ok,
      }
    } catch (error) {
      if (signal.aborted) return
      const detail = error instanceof Error ? error.message : 'Connection failed'
      const text = detail === "Use this app's origin to change application state."
        ? 'Set NZBSCOUT_SERVER_BASE_URL (YAML server.base_url) to the URL you open in your browser, then restart nzb-scout.'
        : detail
      testState[target][name] = { running: false, text, failed: true }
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

  async function setRestartState(next: 'idle' | 'confirm' | 'confirm-archive') {
    restartState = next
    await tick()
    if (next === 'idle') restartAction?.focus()
    else if (!restartBlocked) restartConfirmation?.focus()
    else document.getElementById('settings-restart-unsaved')?.focus()
  }

  async function restartServer(confirm = false) {
    if (restartBlocked || restartBusy || restartState === 'restarting') return
    restartBusy = true
    restartError = ''
    try {
      const response = await fetch('/api/v1/server/restart', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
        body: JSON.stringify(confirm ? { confirm: true } : {}),
      })
      const body = await response.json().catch(() => null) as {
        error?: { code?: string; message?: string }
        run?: RestartRun
      } | null
      if (response.status === 409 && body?.error?.code === 'archive_running') {
        restartRun = body.run ?? null
        restartBusy = false
        await setRestartState('confirm-archive')
        return
      }
      if (!response.ok) {
        restartError = body?.error?.message ?? `The restart request failed (HTTP ${response.status}).`
        restartState = 'idle'
        return
      }
      restartState = 'restarting'
      restartRun = null
      if (await waitForRestart()) {
        await loadConfig(pending.signal)
        abookStatusRevision++
        await Promise.all([loadConnectionStatus(), connectionSetup?.refreshAfterRestart()])
        if (saveStatus && view && !view.restartRequired) saveStatus = 'Changes saved.'
      }
      restartState = 'idle'
    } catch {
      restartError = 'Could not reach the server to request a restart.'
      restartState = 'idle'
    } finally {
      restartBusy = false
    }
  }

  async function waitForRestart() {
    // The accepted response arrives before shutdown begins, so wait for the
    // old listener to close, then poll the health endpoint until the
    // restarted service answers again.
    const deadline = Date.now() + 120_000
    await new Promise((resolve) => setTimeout(resolve, 1500))
    while (!pending.signal.aborted && Date.now() < deadline) {
      try {
        if ((await fetch('/healthz', { cache: 'no-store', signal: pending.signal })).ok) return true
      } catch {
        // The service is still down.
      }
      if (pending.signal.aborted) return false
      await new Promise((resolve) => setTimeout(resolve, 1000))
    }
    if (pending.signal.aborted) return false
    restartError = 'The server has not come back yet. It may still be restarting, or the deployment has no restart policy.'
    return false
  }
</script>

{#snippet settingLocation(path: string, field: Field)}
  {@const keys = path.split('.')}
  <div class="setting-location">
    <div>YAML {#if keys.length === 3 && (keys[0] === 'providers' || keys[0] === 'engines')}<code class="yaml-key">{keys[0]}</code> entry named <code class="yaml-key">{keys[1]}</code>, key <code class="yaml-key">{keys[2]}</code>{:else}<code class="yaml-key">{path}</code>{/if}</div>
    {#if field.envVar}<div>Environment <code class="env-var">{field.envVar}</code></div>{/if}
    {#if field.envFileVar}<div>Secret file <code class="env-var">{field.envFileVar}</code></div>{/if}
  </div>
{/snippet}

{#snippet engineStageSelect(path: string, field: Field, id: string, description: string, label?: string)}
  <select {id} value={String(editValue(path, field))} disabled={!field.editable || saving} aria-label={label} aria-describedby={description}
    onchange={(event) => edit(path, field, event.currentTarget.value)}>
    {#each Object.entries(engineStageLabels) as [stage, name] (stage)}
      <option value={stage}>{name}</option>
    {/each}
  </select>
{/snippet}

{#snippet configurationField(path: string, field: Field)}
  {@const fieldId = `config-${path}`}
  {@const value = editValue(path, field)}
  {@const help = settingHelp[path] ?? settingHelp[path.replace(/^(engines|providers)\.[^.]+\./, '$1.')]}
  {@const emptyValue = path === visibleCategoriesPath ? 'All categories' : path === boardMappingsPath ? 'No mappings' : 'Empty'}
  {@const isCategoryGroup = path === visibleCategoriesPath || path === boardMappingsPath}
  <div id={`setting-${path}`} tabindex="-1" class="config-row" class:group-config={path === directGroupsPath}>
    <div class="field-label">
      <div class="field-title">
        {#if field.editable && field.set === undefined && !isCategoryGroup}<label for={fieldId}>{displayName(path)}</label>
        {:else}<strong id={isCategoryGroup ? fieldId : undefined}>{displayName(path)}</strong>{/if}
        {#if help}
          <button
            type="button"
            class="setting-help"
            aria-label={`About ${displayName(path)}`}
            aria-expanded={expandedHelp.has(path)}
            aria-controls={`${fieldId}-help`}
            onclick={() => { if (!expandedHelp.delete(path)) expandedHelp.add(path) }}
          >ⓘ</button>
        {/if}
      </div>
      {#if help}<p id={`${fieldId}-help`} class="setting-help-copy" hidden={!expandedHelp.has(path)}>{help}</p>{/if}
      <div id={`${fieldId}-source`} class="field-source muted">
        <span class="source-tag" data-source={field.source}>{sourceLabels[field.source] ?? field.source}</span>
        {#if !field.editable && field.set === undefined}<span>Locked</span>{/if}
        {#if field.reason}<p>{field.reason}</p>{/if}
        {#if !field.editable || field.set === false}{@render settingLocation(path, field)}{/if}
        {#if path === directGroupsPath && field.editable}<p>Groups are searched in this order. To add several, separate their names with commas.</p>{/if}
      </div>
    </div>
    <div class="field-control">
      {#if path === directGroupsPath}
        <DirectGroups
          id={fieldId}
          groups={Array.isArray(value) ? value : []}
          editable={field.editable}
          bind:entry={groupInput}
          provider={directProvider}
          providerProblem={groupProviderProblem}
          onChange={(groups) => edit(path, field, groups)}
        />
      {:else if field.set !== undefined}
        <span class="secret-state" class:is-set={field.set}>{field.set ? 'Set' : 'Empty'}</span>
      {:else if field.editable}
        {#if path === visibleCategoriesPath}
          {@const selected = Array.isArray(value) ? value : []}
          {@const choices = sabCategoryChoices([...liveCategories, ...selected])}
          <p class="field-note" id={`${fieldId}-instructions`}>Leave all unchecked to show every available category.</p>
          {#if choices.length}
            <div class="category-choices" role="group" aria-labelledby={fieldId} aria-describedby={`${fieldId}-instructions`}>
              {#each choices as choice (choice)}
                <label>
                  <input type="checkbox" checked={selected.includes(choice)}
                    onchange={(event) => edit(path, field, event.currentTarget.checked
                      ? [...selected, choice] : selected.filter((item) => item !== choice))} />
                  <span>{choice}{#if !liveCategories.includes(choice)} <small>{categories ? 'Not listed by {clientName}' : 'Saved choice'}</small>{/if}</span>
                </label>
              {/each}
            </div>
          {:else}
            <p class="field-note">{categories ? `${clientName} has no selectable categories.` : 'Category choices are unavailable.'}</p>
          {/if}
        {:else if path === boardMappingsPath}
          {@const mappings = Array.isArray(value) ? value : []}
          {@const valid = boardSlug.length <= 128 && /^[a-z0-9]+(-[a-z0-9]+)*$/.test(boardSlug) && mappingCategories.includes(boardCategory)}
          <p class="field-note" id={`${fieldId}-instructions`}>Use the slug after <code>/t/</code> in the forum URL. The mapped category must be visible in the Send drawer.</p>
          <div class="board-mapping-fields" role="group" aria-labelledby={fieldId} aria-describedby={`${fieldId}-instructions`}>
            <label>Forum board slug <input type="text" placeholder="kids-children-12" maxlength="128" bind:value={boardInput} /></label>
            <label>{clientName} category
              <select bind:value={boardCategory}>
                <option value="">{mappingCategories.length ? 'Choose a category' : 'No visible categories available'}</option>
                {#each mappingCategories as choice (choice)}<option value={choice}>{choice}</option>{/each}
              </select>
            </label>
            <button type="button" class="button-ghost" disabled={!valid} onclick={() => addBoardMapping(field, mappings)}>
              {mappings.some((rule) => rule.startsWith(boardSlug + '=')) ? 'Update mapping' : 'Add mapping'}
            </button>
          </div>
          {#if mappings.length}
            <ul class="board-mappings">
              {#each mappings as rule (rule)}
                {@const divider = rule.indexOf('=')}
                {@const slug = rule.slice(0, divider)}
                <li>
                  <span><code>{slug}</code> → {rule.slice(divider + 1)}</span>
                  <button type="button" class="button-ghost" aria-label={`Remove mapping for ${slug}`}
                    onclick={() => edit(path, field, mappings.filter((entry) => entry !== rule))}>Remove</button>
                </li>
              {/each}
            </ul>
          {/if}
        {:else if typeof field.value === 'boolean'}
          <input id={fieldId} type="checkbox" checked={value === true} aria-describedby={`${fieldId}-source`} onchange={(event) => edit(path, field, event.currentTarget.checked)} />
        {:else if path.startsWith('engines.') && path.endsWith('.stage')}
          {@render engineStageSelect(path, field, fieldId, `${fieldId}-source`)}
        {:else if path === archiveSchedulePath}
          <select id={fieldId} value={String(value ?? 'off')} aria-describedby={`${fieldId}-source`} onchange={(event) => edit(path, field, event.currentTarget.value)}>
            {#each Object.entries(archiveScheduleLabels) as [option, label] (option)}
              <option value={option}>{label}</option>
            {/each}
          </select>
        {:else if path === archiveWeekdayPath}
          <select id={fieldId} value={String(value)} aria-describedby={`${fieldId}-source`} onchange={(event) => edit(path, field, event.currentTarget.value)}>
            {#each weekdays as day (day)}
              <option value={day.toLowerCase()}>{day}</option>
            {/each}
          </select>
        {:else if path === archiveTimePath}
          <input id={fieldId} type="time" required value={String(value)} aria-describedby={`${fieldId}-source`} onchange={(event) => edit(path, field, event.currentTarget.value)} />
        {:else if path === archiveTimezonePath}
          <input id={fieldId} type="text" required value={String(value)} aria-describedby={`${fieldId}-source`} oninput={(event) => edit(path, field, event.currentTarget.value)} />
          {#if browserTimezone && value !== browserTimezone}
            <button type="button" class="button-ghost" onclick={() => edit(path, field, browserTimezone)}>Use browser time zone</button>
          {/if}
        {:else if path === directProviderPath}
          <select id={fieldId} value={directProvider?.name ?? String(value ?? '')}
            disabled={!providers?.length}
            aria-describedby={`${fieldId}-source`}
            onchange={(event) => edit(path, field, event.currentTarget.value)}>
            {#if !directProvider}
              <option value={String(value ?? '')} disabled>{String(value || 'Choose a provider')}</option>
            {/if}
            {#each providers ?? [] as option (option.name)}
              <option value={option.name}>{option.name}{option.host ? ' · ' + option.host : ''}{option.disabledReason ? ' (unavailable)' : ''}</option>
            {/each}
          </select>
        {:else if path === 'download_client'}
          <select id={fieldId} value={String(value ?? '')} aria-describedby={`${fieldId}-source`} onchange={(event) => edit(path, field, event.currentTarget.value)}>
            <option value="sabnzbd">SABnzbd</option>
            <option value="nzbget">NZBGet</option>
          </select>
        {:else if path === 'sabnzbd.priority' || path === 'nzbget.priority'}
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
          <input id={fieldId} type="text" value={Array.isArray(value) ? value.join(', ') : ''} aria-describedby={`${fieldId}-source`} onblur={(event) => edit(path, field, splitList(event.currentTarget.value))} />
        {:else}
          <input id={fieldId} type="text" value={String(value ?? '')} aria-describedby={`${fieldId}-source`} oninput={(event) => edit(path, field, event.currentTarget.value)} />
        {/if}
      {:else}
        <span class="mono field-readonly">{path === 'header_archive_dir' && !field.value ? 'Not configured' : formatValue(field.value, emptyValue)}</span>
      {/if}
      {#if path === archiveTimezonePath}
        {@const current = archiveClock(value)}
        {#if current}<p class="field-note">Current time in this zone <strong>{current}</strong></p>
        {:else}<p class="field-note">Enter an IANA time zone such as America/Denver or UTC.</p>{/if}
      {/if}
      {#if field.set === undefined && Object.hasOwn(field, 'pending')}
        <p class="field-note">Active {formatValue(field.value, emptyValue)}. After restart {formatValue(field.pending, emptyValue)}.</p>
      {/if}
    </div>
  </div>
{/snippet}

<svelte:head><title>Settings · nzb-scout</title></svelte:head>

<header class="settings-heading">
  <div>
    <h1>Settings</h1>
    <a href="/getting-started">Getting started</a>
  </div>
  <label class="setting-search">Find a setting <input type="search" bind:value={settingSearch} /></label>
</header>
<div class="settings-layout">
<nav class="settings-sections" aria-label="Settings sections">
  {#each sections as item (item.key)}
    <button id={`settings-nav-${item.key}`} type="button" class="button-ghost" aria-pressed={!filtering && section === item.key} onclick={() => selectSection(item.key)}>{item.label}</button>
  {/each}
</nav>
<div class="settings-content">
{#if view && (dirty || saveStatus || configError || showRestartShortcut)}
  <div class="settings-save" role="group" aria-label="Settings changes">
    {#if configError}
      <p class="failed" role="alert"><EnvironmentText text={configError} /></p>
    {:else if saveStatus}
      <p role="status">{saveStatus}</p>
    {:else if dirty}
      <p class="muted">Unsaved changes</p>
    {:else if showRestartShortcut}
      <p role="status">Saved changes will take effect after restart.</p>
    {/if}
    {#if dirty || showRestartShortcut}
      <div class="form-actions">
        {#if showRestartShortcut}
          <button type="button" class="button-ghost" onclick={openRestartPanel}>Review restart</button>
        {/if}
        {#if dirty}
          <button type="button" class="button-ghost" disabled={saving} onclick={discard}>Discard edits</button>
          <button type="submit" form="settings-configuration-form" class="button-action" disabled={saving}>{saving ? 'Saving…' : 'Save changes'}</button>
        {/if}
      </div>
    {/if}
  </div>
{/if}

{#if !filtering && section === 'search'}
<section class="settings-panel engine-panel" aria-labelledby="settings-engines">
  <h2 id="settings-engines">Search engines</h2>
  {#if engines?.length}
    {#if engines.some((engine) => view?.fields[`engines.${engine.name}.stage`])}
      <p id="engine-stage-help" class="field-note">Engines in the same stage can search together. Later stages wait for earlier ones to finish. Stop at first hit stops other running engines and skips engines still waiting. Save and restart to apply changes.</p>
    {/if}
    <ul class="summary-list">
      {#each engines as engine (engine.name)}
        {@const engineLabel = engineLabels[engine.name] ?? engine.name}
        {@const stagePath = `engines.${engine.name}.stage`}
        {@const stage = view?.fields[stagePath]}
        {@const stageId = `search-stage-${engine.name}`}
        <li id={`settings-engine-${engine.name}`} tabindex="-1" class="engine-row">
          <div>
            <strong>{engineLabels[engine.name] ?? engine.name}</strong>
            <span class="status-pill" data-status={engine.enabled ? 'completed' : undefined}>{engine.enabled ? 'On' : 'Off'}</span>
            {#if engine.disabledReason}<p class="muted">{engine.disabledReason}</p>{/if}
            {#if engine.lastOk || engine.lastError || engine.p50Ms !== undefined}
              <p class="muted">
                {#if engine.healthy !== undefined && !testState.engines[engine.name]}{engine.healthy ? 'Latest attempt passed.' : 'Latest attempt failed.'} {/if}
                {#if engine.lastOk}Recorded success {new Date(engine.lastOk).toLocaleString()}. {/if}
                {#if engine.p50Ms !== undefined}Median {engine.p50Ms} ms. {/if}
                {#if engine.healthy === false && engine.lastError && !testState.engines[engine.name]}{engine.lastError}{/if}
              </p>
            {/if}
          </div>
          <div class="engine-actions">
            {#if stage}
              <div class="engine-stage">
                {@render engineStageSelect(stagePath, stage, stageId, `engine-stage-help ${stageId}-details`, `Search stage for ${engineLabel}`)}
                <div id={`${stageId}-details`} class="field-note">
                  {#if !stage.editable && stage.reason}{stage.reason}{/if}
                  {#if Object.hasOwn(stage, 'pending')}
                    Active {engineStageLabels[String(stage.value)]}. After restart {engineStageLabels[String(stage.pending)]}.
                  {/if}
                </div>
              </div>
            {/if}
            {#if view?.fields[engineConfigPath(engine)]}
              <a class="button-ghost" href={`/settings?section=${engineConfigSection(engine)}#setting-${engineConfigPath(engine)}`} onclick={(event) => openEngineConfig(event, engine)} aria-label={`Configure ${engineLabels[engine.name] ?? engine.name}`}>Configure</a>
            {/if}
            {#if engine.enabled && !engine.disabledReason}
              <button type="button" class="button-ghost" disabled={testState.engines[engine.name]?.running} onclick={() => testConnection('engines', engine.name)} aria-label={`Test ${engineLabels[engine.name] ?? engine.name}`}>Test</button>
            {/if}
          </div>
          {#if testState.engines[engine.name]}
            <p role="status" class="connection-test" class:failed={testState.engines[engine.name].failed}><EnvironmentText text={testState.engines[engine.name].text} /></p>
          {/if}
        </li>
      {/each}
    </ul>
  {:else}
    <p class="muted">{engineError || (engines ? 'No search engines are available.' : 'Loading search engines…')}</p>
  {/if}
</section>
{/if}

<div hidden={filtering ? !abookConnectionMatches : section !== 'connections'}>
<section class="settings-panel" aria-labelledby="settings-providers" hidden={filtering}>
  <h2 id="settings-providers" tabindex="-1">Providers</h2>
  {#if providers?.length}
    <ul class="summary-list">
      {#each providers as provider (provider.name)}
        <li class="provider-row">
          <div>
            <strong>{provider.name}</strong>
            {#if provider.host}<p class="mono provider-host">{provider.host}</p>{/if}
            <p class="muted">{provider.connections} {provider.connections === 1 ? 'connection' : 'connections'}{#if provider.overview} · overview {provider.overview}{/if}</p>
            {#if provider.disabledReason}<p class="muted">{provider.disabledReason}</p>{/if}
          </div>
          {#if !provider.disabledReason}
            <button type="button" class="button-ghost" disabled={testState.providers[provider.name]?.running} onclick={() => testConnection('providers', provider.name)} aria-label={`Test connection to ${provider.name}`}>Test connection</button>
          {/if}
          {#if testState.providers[provider.name]}
            <p role="status" class="connection-test" class:failed={testState.providers[provider.name].failed}><EnvironmentText text={testState.providers[provider.name].text} /></p>
          {/if}
        </li>
      {/each}
    </ul>
  {:else}
    <p class="muted">{providerError || (providers ? 'No providers are configured.' : 'Loading providers…')}</p>
  {/if}
</section>

{#if view}
  <ConnectionSetup bind:this={connectionSetup} enabled={view.setupEnabled === true} onSaved={() => { void loadConfig() }} />
{/if}

<section class="settings-panel" aria-labelledby="abook-link">
  <h2 id="abook-link" tabindex="-1">abook.link</h2>
  {#key abookStatusRevision}
    <AbookConnection setupEnabled={view?.setupEnabled === true} onSetup={openAbookSetup} />
  {/key}
</section>
</div>

{#if !filtering && section === 'downloads'}
<section class="settings-panel" aria-labelledby="settings-sabnzbd">
  <h2 id="settings-sabnzbd" tabindex="-1">{clientName}</h2>
  <dl class="connection-info">
    {#if sabConfigured}
      <dt>URL</dt><dd class="mono">{formatValue(view?.fields[`${activeClient}.url`]?.value)}</dd>
    {/if}
    <dt>Connection</dt>
    <dd>
      {#if categories}
        <span class="status-pill" data-status="completed">{activeClient === 'nzbget' ? 'Connected' : 'API key verified'}</span>
      {:else if sabConfigured === false}
        <span class="status-pill">Not configured</span>
      {:else if categoryError}
        <span class="status-pill" data-status="failed">Unavailable</span>
        <p class="failed"><EnvironmentText text={categoryError} /></p>
        <button type="button" class="button-ghost" onclick={loadSAB}>Retry {clientName} connection</button>
      {:else}
        Checking…
      {/if}
    </dd>
    {#if categories}
      <dt>Categories</dt>
      <dd>
        {#if liveCategories.length}
          {liveCategories.length} {liveCategories.length === 1 ? 'available category' : 'available categories'}
        {:else}
          No selectable categories
        {/if}
      </dd>
    {/if}
  </dl>
  {#if sabConfigured === false}
    <p class="muted">Connect {clientName} to send NZBs from nzb-scout.</p>
  {/if}
  <button type="button" class="button-ghost edit-connection" onclick={openConnections}>Edit connection in Connections</button>
</section>
{/if}

{#snippet restartDraftWarning()}
  {#if restartBlocked}
    <p id="settings-restart-unsaved" tabindex="-1" class="muted">Save or discard your edits before restarting.</p>
    {#if connectionDirty}
      <button type="button" class="button-ghost" onclick={reviewConnectionDrafts}>Review connection edits</button>
    {/if}
  {/if}
{/snippet}

{#if showRestartPanel && view}
<section class="settings-panel" aria-labelledby="settings-server-restart">
  <h2 id="settings-server-restart" tabindex="-1">Server</h2>
  {#if view.restartRequired}
    <p class="pending-note" role="status">Saved changes will take effect after a restart.</p>
  {/if}
  {#if restartState === 'restarting'}
    <p role="status">Restarting nzb-scout… The settings reload when the service is back.</p>
  {:else if restartState === 'confirm-archive'}
    <p class="failed" role="alert">
      A header archive run{restartRun?.provider ? ` on ${restartRun.provider}` : ''}{restartRun?.group ? ` for ${restartRun.group}` : ''} is active.
      Restarting cancels it along with any in-flight searches and uploads.
    </p>
    {@render restartDraftWarning()}
    <div class="form-actions">
      <button type="button" class="button-ghost" disabled={restartBusy} onclick={() => { restartRun = null; void setRestartState('idle') }}>Keep running</button>
      <button type="button" class="button-action" bind:this={restartConfirmation} disabled={restartBlocked || restartBusy} onclick={() => restartServer(true)}>{restartBusy ? 'Restarting…' : 'Cancel run and restart'}</button>
    </div>
  {:else}
    <p class="muted">Restarting applies saved settings that take effect after restart. In-flight archive runs, searches and uploads are cancelled. The deployment must run under a restart policy such as <code>restart: unless-stopped</code> or the service stays stopped.</p>
    {#if restartState === 'confirm'}
      {@render restartDraftWarning()}
      <div class="form-actions">
        <button type="button" class="button-ghost" disabled={restartBusy} onclick={() => setRestartState('idle')}>Keep running</button>
        <button type="button" class="button-action" bind:this={restartConfirmation} disabled={restartBlocked || restartBusy} onclick={() => restartServer()}>{restartBusy ? 'Restarting…' : 'Confirm restart'}</button>
      </div>
    {:else}
      <button type="button" class="button-ghost" bind:this={restartAction} onclick={() => { restartError = ''; void setRestartState('confirm') }}>Restart server</button>
    {/if}
  {/if}
  {#if restartError}<p class="failed" role="alert"><EnvironmentText text={restartError} /></p>{/if}
</section>
{/if}

{#if section !== 'shortcuts' || filtering || dirty || saveStatus || configError}
<section class="settings-panel" aria-labelledby="settings-configuration" hidden={(abookConnectionMatches || restartMatches || shortcutsMatches) && !visibleGroups.length}>
  <h2 id="settings-configuration">{filtering ? 'Matching settings' : section === 'directsearch' ? 'Direct search' : section === 'downloads' ? 'Downloads' : 'Configuration'}</h2>
  {#if configError && !view}<p role="alert" class="failed"><EnvironmentText text={configError} /></p>{/if}
  {#if view}
    <form id="settings-configuration-form" onsubmit={save}>
      <fieldset disabled={saving} aria-labelledby="settings-configuration">
        {#if filtering && !visibleGroups.length && !abookConnectionMatches && !restartMatches && !shortcutsMatches}
          <p class="muted" role="status">No settings match your search.</p>
        {:else if !filtering && section === 'directsearch' && !visibleGroups.length}
          <p class="muted">Add Direct search to your YAML configuration to edit it here.</p>
        {/if}
        {#each visibleGroups as group (group.key)}
          {#if filtering || group.key === 'directsearch' || group.key === 'sabnzbd' || group.key === 'nzbget' || group.key === 'download_client'}
            <div class="matching-group">
              {#if filtering}<h3>{group.label}</h3>{/if}
              {#each group.fields as [path, field] (path)}
                {@render configurationField(path, field)}
              {/each}
            </div>
          {:else}
            <details open={group.key === 'search'} class:direct-tuning={group.key === 'direct-tuning'}>
              <summary>{group.label}</summary>
              {#each group.fields as [path, field] (path)}
                {@render configurationField(path, field)}
              {/each}
            </details>
          {/if}
        {/each}
      </fieldset>
    </form>
  {:else if configError}
    <button type="button" class="button-ghost" onclick={loadConfigForPage}>Try again</button>
  {:else}
    <p class="muted" role="status">Loading configuration…</p>
  {/if}
</section>
{/if}

{#if showShortcuts && appBase}
  <section class="settings-panel" aria-labelledby="settings-shortcuts">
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

{#if buildCommit || buildDate}
  <footer class="build-info muted">
    {#if buildCommit}<span>Commit <code>{buildCommit}</code></span>{/if}
    {#if buildDate}<span>Built <time datetime={buildDate}>{new Date(buildDate).toLocaleDateString()}</time></span>{/if}
  </footer>
{/if}
</div>
</div>

<style>
  .settings-heading { display: grid; gap: .75rem 1.5rem; margin-block-end: 1rem; }
  .settings-heading h1 { margin: 0; }
  .setting-search { display: grid; gap: .375rem; }
  .settings-sections { display: grid; grid-template-columns: repeat(5, minmax(0, 1fr)); gap: .5rem; margin-block-end: 1rem; }
  .settings-sections button { min-block-size: 2.75rem; padding-inline: .5rem; }
  .settings-sections button[aria-pressed='true'] { border-color: var(--action); background: var(--surface-subtle); color: var(--action); }
  .settings-content { min-inline-size: 0; }
  .settings-panel { min-inline-size: 0; padding: clamp(14px, 2.4vw, 24px); border: 1px solid var(--line); border-radius: var(--panel-radius); background: var(--petrol-raised); box-shadow: var(--shadow-panel); }
  .engine-panel, .settings-panel[aria-labelledby='settings-providers'], .settings-panel[aria-labelledby='abook-link'], .settings-panel[aria-labelledby='settings-sabnzbd'], .settings-panel[aria-labelledby='settings-server-restart'], .settings-panel[aria-labelledby='settings-configuration'], .settings-panel[aria-labelledby='settings-shortcuts'] { margin-block-end: 16px; }
  .settings-panel > h2 { margin-block-end: 14px; }
  .settings-panel > p:last-child { margin-block-end: 0; }
  .summary-list { list-style: none; margin: 0; padding: 0; }
  .engine-row, .provider-row { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 4px 12px; border-block-start: 1px solid var(--line); padding-block: 12px; align-items: start; overflow-wrap: anywhere; }
  .engine-row:last-child, .provider-row:last-child { padding-block-end: 0; }
  .engine-actions { display: flex; flex-wrap: wrap; justify-content: flex-end; align-items: start; gap: 4px; }
  .engine-stage { min-inline-size: 0; max-inline-size: 13rem; }
  .engine-stage select { max-inline-size: 100%; }
  .engine-stage .field-note:empty { display: none; }
  .summary-list .status-pill { margin-inline-start: 4px; }
  .summary-list p { margin: 4px 0 0; }
  .provider-host { font-size: var(--t-small); }
  .connection-test { grid-column: 1 / -1; color: var(--lichen); }
  .connection-info { display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: 10px 14px; margin: 0; }
  .connection-info dd { margin: 0; overflow-wrap: anywhere; }
  .connection-info dt { color: var(--lichen); padding-block-start: 1px; }
  .edit-connection { margin-block-start: .75rem; }
  .category-choices { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(10rem, 100%), 1fr)); gap: .25rem .75rem; margin-block-start: .5rem; }
  .category-choices label { display: flex; align-items: center; min-block-size: 2.25rem; gap: .5rem; }
  .category-choices input { flex: none; }
  .category-choices small { display: block; color: var(--lichen); }
  .board-mapping-fields { display: flex; flex-wrap: wrap; align-items: end; gap: .5rem; margin-block-start: .5rem; }
  .board-mapping-fields label { flex: 1 1 10rem; min-inline-size: 0; }
  .board-mapping-fields input, .board-mapping-fields select { inline-size: 100%; }
  .board-mappings { display: grid; gap: .5rem; padding: 0; margin-block: .5rem 0; list-style: none; }
  .board-mappings li { display: flex; align-items: center; justify-content: space-between; gap: .5rem; }
  .board-mappings li > span { overflow-wrap: anywhere; }
  fieldset { padding: 0; border: 0; min-inline-size: 0; margin: 0; }
  details { border-block-start: 1px solid var(--line); }
  details:last-of-type { border-block-end: 1px solid var(--line); }
  summary { min-block-size: 44px; padding: 10px 8px; align-content: center; border-radius: 8px; font-weight: 600; cursor: pointer; }
  summary:hover, details[open] summary { background: var(--surface-subtle); }
  summary::marker { color: var(--lichen); }
  details.direct-tuning { margin-block-start: .75rem; border: 1px solid var(--line); border-radius: .5rem; background: var(--surface-subtle); }
  details.direct-tuning summary { padding-inline: .75rem; }
  .matching-group + .matching-group { margin-block-start: 1.5rem; }
  .matching-group h3 { margin-block: 0 .5rem; }
  .config-row { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 12px; border-block-start: 1px solid var(--line); padding: 12px 8px; align-items: start; }
  .config-row.group-config { grid-template-columns: minmax(0, 1fr); }
  .field-label, .field-control { min-inline-size: 0; overflow-wrap: anywhere; }
  .field-title { display: flex; align-items: center; gap: .375rem; }
  .setting-help { flex: none; inline-size: 1.875rem; min-block-size: 1.875rem; padding: 0; border-color: transparent; border-radius: 50%; background: transparent; font-size: .9rem; color: var(--lichen); }
  .setting-help[aria-expanded='true'] { color: var(--timeline); border-color: var(--timeline); background: var(--surface-subtle); }
  .setting-help-copy { margin: .375rem 0 0; padding: .375rem .5rem; border-inline-start: 2px solid var(--timeline); border-radius: 0 .375rem .375rem 0; background: color-mix(in oklch, var(--timeline) 8%, var(--petrol-raised)); color: var(--timeline); font-size: var(--t-small); }
  .setting-location { line-height: 1.55; }
  .setting-location code { overflow-wrap: anywhere; }
  .field-source { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 8px; margin-block-start: 6px; font-size: var(--t-small); }
  .source-tag { padding: 2px 6px; border: 1px solid var(--line); border-radius: 4px; background: var(--surface-subtle); }
  .source-tag[data-source='file'] { color: var(--timeline); border-color: color-mix(in oklch, var(--timeline) 35%, var(--line)); background: color-mix(in oklch, var(--timeline) 10%, var(--petrol-raised)); }
  .source-tag:is([data-source='env'], [data-source='env-file'], [data-source='flag']) { color: var(--action); border-color: color-mix(in oklch, var(--action) 35%, var(--line)); background: var(--action-wash); }
  .secret-state { display: inline-block; padding: .125rem .5rem; border: 1px solid var(--line); border-radius: 2rem; color: var(--lichen); font-size: var(--t-small); font-weight: 600; }
  .secret-state.is-set { color: var(--verdigris); border-color: color-mix(in oklch, var(--verdigris) 35%, var(--line)); background: color-mix(in oklch, var(--verdigris) 8%, var(--petrol-raised)); }
  .field-source p { flex-basis: 100%; margin: 0; }
  .field-control input:not([type='checkbox']), .field-control select { width: 100%; }
  .field-control input[type='checkbox'] { inline-size: 1.2rem; block-size: 1.2rem; }
  .field-readonly { overflow-wrap: anywhere; }
  .field-note { margin: 4px 0 0; color: var(--lichen); font-size: var(--t-small); }
  .settings-save {
    position: sticky;
    z-index: 3;
    inset-block-start: calc(var(--app-bar-height) + .5rem);
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: .5rem 1rem;
    padding: .625rem .75rem;
    margin-block-end: 1rem;
    border: 1px solid var(--action);
    border-radius: var(--panel-radius);
    background: var(--petrol-raised);
    box-shadow: var(--shadow-panel);
  }
  .settings-save p { margin: 0; }
  .failed { color: var(--signal-text); }
  .pending-note { padding: 8px 12px; border: 1px solid var(--sodium); border-radius: 8px; background: var(--sodium-wash); font-weight: 600; }
  .shortcut-actions, .build-info { display: flex; flex-wrap: wrap; gap: 8px 12px; align-items: center; }
  .shortcut-actions { margin-block-end: 10px; }
  .url-example + .url-example { margin-block-start: 12px; }
  .url-example > div { display: flex; gap: 8px; margin-block-start: 4px; }
  .url-example input { min-width: 0; flex: 1; }
  .build-info { border-block-start: 1px solid var(--line); gap: 4px 12px; padding-block: 12px; font-size: var(--t-small); }
  @media (min-width: 820px) {
    .settings-heading { grid-template-columns: minmax(0, 1fr) minmax(16rem, 22rem); align-items: end; }
    .config-row { grid-template-columns: minmax(12rem, 1fr) minmax(0, 2fr); }
  }
  @media (min-width: 1000px) {
    .settings-layout { display: grid; grid-template-columns: 11rem minmax(0, 1fr); gap: clamp(1rem, 3vw, 2rem); align-items: start; }
    .settings-sections { position: sticky; inset-block-start: calc(var(--app-bar-height) + 1rem); grid-template-columns: minmax(0, 1fr); gap: .25rem; }
    .settings-sections button { justify-content: flex-start; padding-inline: .75rem; border-color: transparent; background: transparent; }
    .settings-sections button:hover { background: var(--surface-subtle); }
  }
  @media (max-width: 639px) {
    .settings-sections { grid-template-columns: repeat(3, minmax(0, 1fr)); gap: .375rem; }
    .settings-sections button { font-size: var(--t-small); padding-inline: .25rem; }
    .engine-row:has(.engine-stage), .provider-row { grid-template-columns: minmax(0, 1fr); gap: 8px; }
    .engine-row:has(.engine-stage) .engine-actions { justify-content: flex-start; }
    .provider-row button { justify-self: start; }
    .connection-info .mono { font-size: var(--t-small); }
    .config-row { grid-template-columns: minmax(0, 1fr); gap: 8px; }
    .config-row:has(> .field-control > input[type='checkbox']) { grid-template-columns: minmax(0, 1fr) auto; align-items: center; }
    .config-row:has(> .field-control > input[type='checkbox']) label { display: inline-flex; min-height: 44px; align-items: center; }
  }
</style>
