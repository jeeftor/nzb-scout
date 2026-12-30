<script lang="ts">
  import EngineBadges from '../components/EngineBadges.svelte'
  import EnvironmentText from '../components/EnvironmentText.svelte'
  import { onMount } from 'svelte'
  import SendDrawer from '../components/SendDrawer.svelte'
  import { parsePostDate, postTimestampFormat } from '../lib/post-date'
  import SearchSweep, { type DirectScan } from '../components/SearchSweep.svelte'
  import SetupChecklist from '../components/SetupChecklist.svelte'
  import { post, request } from '../lib/api'
  import { engineName } from '../lib/engine-name'
  import { createSABStatusPoller, sabStatusLabel } from '../lib/sab-status'
  import { downloadClientName } from '../lib/download-client'
  import type { components } from '../lib/schema'

  type Job = components['schemas']['Job']
  type Result = components['schemas']['Result']
  type QueryInput = components['schemas']['QueryInput']
  type EngineState = components['schemas']['EngineState']
  type OneShot = components['schemas']['OneShot']
  type Send = components['schemas']['SendRecord']
  type SABStatus = components['schemas']['SABStatus']
  type CheckReport = components['schemas']['CheckReport']
  type ProviderCheck = components['schemas']['ProviderCheck']
  type Capabilities = components['schemas']['Capabilities']
  type ConfigView = components['schemas']['ConfigView']
  type Engine = { name: string; enabled: boolean; disabledReason?: string }

  let { url, canAutoSend }: { url: URL; canAutoSend: boolean } = $props()

  const guideKey = 'nzb-scout.getting-started.dismissed'
  const publicEngines = new Set(['nzbindex', 'binsearch'])
  const checklistRequested = $derived(url.pathname === '/getting-started' ||
    ((url.pathname === '/' || url.pathname === '/search') && url.search === '?getting-started=1'))
  let guideOpen = $state(false)
  let setupConfig = $state<ConfigView | null>()
  let enginesLoaded = $state<boolean>()

  let header = $state('')
  let title = $state('')
  let password = $state('')
  let groups = $state<string[]>([])
  let configuredGroups = $state<string[]>()
  let groupConfigError = $state(false)
  let limitGroups = $state(false)
  const hasGroupChoices = $derived(groups.length > 0 || !!configuredGroups?.length)
  const selectedGroups = $derived(configuredGroups?.filter((group) => !groups.length || groups.includes(group)) ?? [])
  const groupsFromSearch = $derived(groups.some((group, index) => group !== selectedGroups[index]))
  let date = $state('')
  let sourceUrl = $state('')
  let sourceBoard = $state('')
  let engines = $state<Engine[]>([])
  const easynewsAvailable = $derived(enginesLoaded === true
    ? engines.some(({ name, enabled }) => name === 'easynews' && enabled)
    : enginesLoaded === false ? null : undefined)
  const nzbkingAvailable = $derived(enginesLoaded === true
    ? engines.some(({ name, enabled }) => name === 'nzbking' && enabled)
    : enginesLoaded === false ? null : undefined)
  const enabledEngines = $derived(engines.filter(({ enabled }) => enabled))
  let selectedEngines = $state<string[]>([])
  let enginesPicked = $state(false)
  let firstHit = $state(true)
  let firstHitPicked = $state(false)
  const defaultDirectWorkers = 4
  const directWorkerChoices = [1, 2, 3, 4, 5, 6, 7, 8]
  let directWorkers = $state(defaultDirectWorkers)
  let maxResults = $state<number | null>(null)
  let category = $state('')
  let confirmSend = $state(false)
  let editing = $state(true)
  let busy = $state(false)
  let cancelling = $state(false)
  let job = $state<Job | null>(null)
  let target = $state<Result | null>(null)
  let capabilities = $state<Capabilities | null>()
  let sort = $state('newest')
  let filter = $state('')
  let expanded = $state('')
  let sent = $state<Record<string, Send>>({})
  let status = $state<Record<string, SABStatus>>({})
  const sabStatusPoller = createSABStatusPoller((id, state) => { status[id] = state })
  let scan = $state<DirectScan>()
  let checks = $state<Record<string, CheckReport>>({})
  let activeChecks = $state<Record<string, string>>({})
  let startingChecks = $state<Record<string, boolean>>({})
  let checkErrors = $state<Record<string, string>>({})
  const checkReads = new Set<string>()
  let notice = $state('')
  let error = $state('')
  let downloadErrors = $state<Record<string, string>>({})
  let mounted = false
  let source: EventSource | undefined
  let noticeTimer: ReturnType<typeof setTimeout>
  let resultsArea = $state<HTMLElement>()
  let headerInput = $state<HTMLInputElement>()
  const resultPageSizes = [25, 50, 100]
  let resultsPerPage = $state(50)
  let resultPage = $state(1)
  const noMatches = $derived(job?.status === 'done' && job.results.length === 0)
  const directFailureShown = $derived(job?.error?.code === 'engine_failed' &&
    Object.keys(job.engines).length === 1 && !!job.engines.directsearch?.error)
  const searchError = $derived(error || (directFailureShown ? '' : job?.error?.message) || job?.send?.error?.message)

  const sabConfigured = $derived(capabilities?.sabConfigured === true)
  const clientName = $derived(downloadClientName(capabilities?.downloadClient))
  const checksAvailable = $derived(capabilities?.checksAvailable === true)
  const hasIndexedGroup = $derived((groups.length ? groups : configuredGroups ?? [])
    .some((group) => capabilities?.directArchiveGroups?.includes(group)))
  const directAvailable = $derived(!!date || hasIndexedGroup)
  const applicableEngines = $derived(selectedEngines.filter((name) => name !== 'directsearch' || directAvailable))
  const needsIndexedHeaders = 'Import saved headers for a selected group from Headers to use Direct search.'

  let shown = $derived((job?.results ?? []).filter((result) => !filter || result.engines.includes(filter))
    .sort((left, right) => {
      if (sort === 'size') return right.size - left.size
      if (sort === 'files') return right.files - left.files
      if (sort === 'complete') return (completeness(right) ?? -1) - (completeness(left) ?? -1)
      return Date.parse(right.postedAt) - Date.parse(left.postedAt)
    }))
  const resultPageCount = $derived(Math.max(Math.ceil(shown.length / resultsPerPage), 1))
  const currentResultPage = $derived(Math.min(resultPage, resultPageCount))
  const firstResultIndex = $derived((currentResultPage - 1) * resultsPerPage)
  let displayed = $derived(shown.slice(firstResultIndex, firstResultIndex + resultsPerPage))
  const lastResultIndex = $derived(firstResultIndex + displayed.length)

  $effect(() => {
    if (resultPage > resultPageCount) resultPage = resultPageCount
  })

  onMount(() => {
    const searchPage = url.pathname === '/' || url.pathname === '/search'
    const reopen = checklistRequested
    if (reopen || (searchPage && !url.hash && !url.search)) {
      guideOpen = true
      if (!reopen) {
        try {
          guideOpen = localStorage.getItem(guideKey) !== '1'
        } catch {
          // Show the guide for this visit if browser storage is unavailable.
        }
      }
    }
    mounted = true
    const lifetime = new AbortController()
    request<Engine[]>('/api/v1/engines', { signal: lifetime.signal }).then((available) => {
      engines = available
      enginesLoaded = true
      if (!enginesPicked) selectedEngines = available.filter((engine) => engine.enabled).map((engine) => engine.name)
    }).catch(() => { if (!lifetime.signal.aborted) enginesLoaded = false })
    const groupSettings = request<ConfigView>('/api/v1/config', { signal: lifetime.signal }).then((config) => {
      if (checklistRequested) setupConfig = config
      const value = config.fields['search.first_hit']?.value
      if (typeof value === 'boolean' && !firstHitPicked) firstHit = value
      const configured = config.fields['engines.directsearch.groups']?.value
      configuredGroups = Array.isArray(configured)
        ? [...new Set(configured.filter((group): group is string => typeof group === 'string'))]
        : []
    }).catch(() => {
      if (!lifetime.signal.aborted) {
        groupConfigError = true
        if (checklistRequested) setupConfig = null
      }
    })
    const activeServices = refreshCapabilities(lifetime.signal)
    const poll = setInterval(() => {
      if (sabConfigured) void sabStatusPoller.poll(Object.values(sent), status)
      for (const id of Object.keys(activeChecks)) void refreshCheck(id)
    }, 3000)
    void initialise(activeServices, groupSettings, lifetime.signal)
    return () => {
      mounted = false
      lifetime.abort()
      source?.close()
      source = undefined
      clearInterval(poll)
      sabStatusPoller.reset()
      clearTimeout(noticeTimer)
    }
  })

  function dismissGuide() {
    guideOpen = false
    try {
      localStorage.setItem(guideKey, '1')
    } catch {
      // The guide still closes for the current visit.
    }
    if (location.pathname === '/getting-started' || location.search === '?getting-started=1') {
      history.replaceState(null, '', '/search')
    }
    headerInput?.focus()
  }

  function linkQuery(link: string) {
    const match = /^(?:web\+)?nzblnk:(?:\/\/)?\?([^#]*)$/i.exec(link.trim())
    return match ? new URLSearchParams(match[1]) : null
  }

  function fillFromURL(params: URLSearchParams, includeResultLimit = true) {
    header = params.get('header') ?? params.get('h') ?? ''
    title = params.get('title') ?? params.get('t') ?? ''
    password = params.get('password') ?? params.get('p') ?? ''
    groups = params.has('group') ? params.getAll('group') : params.getAll('g')
    date = params.get('date') ?? params.get('d') ?? ''
    if (includeResultLimit) maxResults = parseResultLimit(params).value
    if (params.has('engines')) {
      selectedEngines = (params.get('engines') ?? '').split(',').filter(Boolean)
      enginesPicked = true
    }
    const choice = params.get('first_hit')
    if (choice === 'true' || choice === 'false') {
      firstHit = choice === 'true'
      firstHitPicked = true
    }
  }

  function parseResultLimit(params: URLSearchParams) {
    const values = params.getAll('max_results')
    const parsed = values.length ? Number(values[0]) : null
    const valid = values.length <= 1 && (values.length === 0 ||
      (/^\d+$/.test(values[0]) && parsed !== null && parsed >= 1 && parsed <= 10000))
    return { value: valid ? parsed : null, valid }
  }

  async function initialise(activeServices: Promise<Capabilities | null>, groupSettings: Promise<void>, signal: AbortSignal) {
    const id = /^\/jobs\/([^/]+)\/?$/.exec(url.pathname)?.[1]
    if (id) {
      busy = true
      try {
        const existing = await request<Job>(`/api/v1/jobs/${encodeURIComponent(id)}`, { signal })
        if (!mounted) return
        const query = existing.query
        header = query.header
        title = query.title
        groups = query.groups ?? []
        limitGroups = query.limitGroups ?? false
        date = query.date ?? ''
        sourceUrl = query.sourceUrl ?? ''
        sourceBoard = query.sourceBoard ?? ''
        directWorkers = query.directWorkers ?? defaultDirectWorkers
        maxResults = query.maxResults ?? null
        firstHit = query.firstHit
        firstHitPicked = true
        if (query.engines?.length) {
          selectedEngines = query.engines
          enginesPicked = true
        }
        attach(existing)
        void restoreSends(existing.id, signal)
      } catch (failure) {
        if (!signal.aborted) error = message(failure, 'This search could not be opened.')
      } finally {
        busy = false
      }
      return
    }
    const outer = url.searchParams
    sourceUrl = outer.get('source_url') ?? ''
    sourceBoard = outer.get('source_board') ?? ''
    const link = url.pathname === '/nzblnk' ? outer.get('link') : null
    const inputParams = link ? linkQuery(link) ?? new URLSearchParams() : outer
    fillFromURL(inputParams, !link)
    const limits = outer.getAll('limit_groups')
    if (limits.length > 1 || (limits.length === 1 && limits[0] !== '0' && limits[0] !== '1')) {
      error = 'Set limit_groups to 0 or 1.'
      return
    }
    limitGroups = limits[0] === '1'
    const workers = outer.getAll('direct_workers')
    if (workers.length > 1 || (workers.length === 1 && !/^[1-8]$/.test(workers[0]))) {
      error = 'Choose one to eight Direct search workers.'
      return
    }
    directWorkers = workers.length ? Number(workers[0]) : defaultDirectWorkers
    const resultLimit = parseResultLimit(link ? outer : inputParams)
    if (!resultLimit.valid) {
      error = 'Set max_results to a whole number from 1 to 10000.'
      return
    }
    maxResults = resultLimit.value
    category = outer.get('cat') ?? ''
    const wantsSend = outer.get('send') === '1'
    confirmSend = wantsSend && !canAutoSend
    if ((header || link) && outer.get('auto') !== '0') {
      const plainLink = link?.replace(/^web\+/i, '')
      const needsArchiveReadiness = !date && enginesPicked && selectedEngines.includes('directsearch')
      if (needsArchiveReadiness || (wantsSend && canAutoSend && header)) {
        const originalQuery = JSON.stringify(makeQuery())
        const available = await activeServices
        if (needsArchiveReadiness) await groupSettings
        // Only the original link can authorize an automatic send.
        if (!mounted || busy || job || originalQuery !== JSON.stringify(makeQuery())) return
        if (wantsSend && canAutoSend && header) {
          if (available?.sabConfigured) {
            await start(undefined, true)
            return
          }
          confirmSend = true
        }
      }
      await start(plainLink)
    } else {
      headerInput?.focus()
    }
  }

  async function restoreSends(id: string, signal: AbortSignal) {
    try {
      const sends = await request<Send[]>(`/api/v1/jobs/${encodeURIComponent(id)}/sends`, { signal })
      if (!mounted || job?.id !== id) return
      for (const send of sends) {
        if (sent[send.resultId]?.id !== send.id) rememberSend(send)
      }
    } catch {
      // A saved search stays usable when its send records cannot be loaded.
    }
  }

  function makeQuery(): QueryInput {
    return {
      header: header.trim(),
      title: title.trim() || undefined,
      password: password || undefined,
      groups: [...new Set(groups)],
      limitGroups: limitGroups || undefined,
      date: date || undefined,
      sourceUrl: sourceUrl || undefined,
      sourceBoard: sourceBoard || undefined,
      engines: enginesPicked && selectedEngines.length ? [...selectedEngines] : undefined,
      firstHit: firstHitPicked ? firstHit : undefined,
      directWorkers: directWorkers === defaultDirectWorkers ? undefined : directWorkers,
      maxResults: maxResults ?? undefined,
    }
  }

  function queryParams(query: QueryInput) {
    const params = new URLSearchParams()
    if (query.header) params.set('header', query.header)
    if (query.title) params.set('title', query.title)
    if (query.password) params.set('password', query.password)
    if (query.date) params.set('date', query.date)
    if (query.sourceUrl) params.set('source_url', query.sourceUrl)
    if (query.sourceBoard) params.set('source_board', query.sourceBoard)
    if (query.limitGroups) params.set('limit_groups', '1')
    for (const item of query.groups ?? []) params.append('group', item)
    if (query.engines?.length) params.set('engines', query.engines.join(','))
    if (query.firstHit !== undefined) params.set('first_hit', String(query.firstHit))
    if (query.directWorkers !== undefined) params.set('direct_workers', String(query.directWorkers))
    if (query.maxResults !== undefined) params.set('max_results', String(query.maxResults))
    return params
  }

  function syncURL() {
    queueMicrotask(() => {
      if (!editing) return
      const params = queryParams(makeQuery())
      const address = params.size ? `/search?${params}` : '/search'
      if (location.pathname + location.search !== address) history.replaceState(null, '', address)
    })
  }

  async function start(link?: string, automaticSend = false) {
    if (busy) return
    const query = makeQuery()
    if (!link && !query.header) {
      error = 'Enter a header to search for.'
      headerInput?.focus()
      return
    }
    if (!link && !applicableEngines.length && (enginesPicked || selectedEngines.length)) {
      error = selectedEngines.includes('directsearch') && !directAvailable
        ? needsIndexedHeaders
        : 'Select a search engine.'
      return
    }
    await runSearch(() => automaticSend
      ? startAutomaticSend(query)
      : post<Job>('/api/v1/jobs', link && !query.limitGroups && !query.sourceUrl && !query.sourceBoard && query.directWorkers === undefined && query.maxResults === undefined ? { nzblnk: link } : query))
  }

  async function repeatSearch() {
    if (!job || busy) return
    const path = `/api/v1/jobs/${encodeURIComponent(job.id)}/repeat`
    confirmSend = false
    await runSearch(() => post<Job>(path))
  }

  async function runSearch(submit: () => Promise<Job>) {
    error = ''
    busy = true
    try {
      const next = await submit()
      if (!mounted) return
      sabStatusPoller.reset()
      sent = {}
      status = {}
      filter = ''
      expanded = ''
      attach(next)
      history.replaceState(null, '', `/jobs/${encodeURIComponent(next.id)}`)
    } catch (failure) {
      error = message(failure, 'The search could not start. Try again.')
    } finally {
      busy = false
    }
  }

  async function startAutomaticSend(query: QueryInput) {
    const params = queryParams(query)
    params.set('send', '1')
    params.set('wait', '0')
    if (category) params.set('cat', category)
    const response = await fetch(`/api/v1/search?${params}`, { cache: 'no-store' })
    const body = await response.json() as Partial<OneShot>
    if (body.job) return body.job
    throw new Error(body.error?.message || 'The search could not start. Try again.')
  }

  function rememberSend(record: Send) {
    const previous = sent[record.resultId]
    // UTC timestamps omit the fraction on an exact second.
    const order = (send: Send) => send.sentAt.replace(/Z$/, '') + ' ' + send.id
    if (!previous || record.id === previous.id || order(record) > order(previous)) sent[record.resultId] = record
  }

  function receive(next: Job) {
    job = next
    if (next.send?.record) rememberSend(next.send.record)
  }

  function attach(next: Job) {
    source?.close()
    resultPage = 1
    scan = undefined
    checks = {}
    activeChecks = {}
    startingChecks = {}
    checkErrors = {}
    downloadErrors = {}
    receive(next)
    editing = false
    const path = `/api/v1/jobs/${encodeURIComponent(next.id)}`
    const connection = new EventSource(`${path}/events`)
    source = connection
    function listen<T>(name: string, callback: (value: T) => void) {
      connection.addEventListener(name, (event: MessageEvent<string>) => {
        if (source !== connection || job?.id !== next.id) return
        try {
          callback(JSON.parse(event.data) as T)
        } catch {
          // The server sends a fresh snapshot whenever the connection is restored.
        }
      })
    }
    async function refresh() {
      try {
        const current = await request<Job>(path)
        if (source === connection) receive(current)
      } catch {
        // EventSource reconnects automatically.
      }
    }
    listen<Job>('snapshot', (snapshot) => {
      receive(snapshot)
      for (const id of new Set([...Object.keys(checks), expanded])) if (id) void refreshCheck(id)
    })
    listen<EngineState & { engine: string }>('engine', ({ engine, ...state }) => {
      if (job) job.engines = { ...job.engines, [engine]: state }
    })
    listen<DirectScan & { engine: string }>('progress', ({ engine, ...progress }) => {
      if (engine === 'directsearch') scan = progress
    })
    listen<{ checkId: string; resultId: string }>('check', ({ checkId, resultId }) => {
      activeChecks[resultId] = checkId
      void refreshCheck(resultId)
    })
    listen<Result>('result', (result) => {
      if (job && !job.results.some(({ id }) => id === result.id)) job.results = [...job.results, result]
    })
    listen<{ results: Result[] }>('results', ({ results }) => { if (job) job.results = results })
    listen<Send>('sent', rememberSend)
    listen<{ status: Job['status'] }>('done', (event) => {
      if (job) job.status = event.status
      void refresh()
    })
    connection.onerror = refresh
  }

  function checkPath(id: string) {
    return `/api/v1/results/${encodeURIComponent(id)}/check`
  }

  async function refreshCheck(id: string) {
    const jobId = job?.id
    if (!jobId || checkReads.has(id)) return
    checkReads.add(id)
    try {
      const report = await request<CheckReport>(checkPath(id))
      if (!mounted || job?.id !== jobId) return
      checks[id] = report
      if (report.status === 'running') activeChecks[id] ??= report.id
      else if (activeChecks[id] === report.id) delete activeChecks[id]
    } catch {
      // A result may not have been checked yet. Active checks retry on the next poll.
    } finally {
      checkReads.delete(id)
    }
  }

  async function runCheck(id: string, full: boolean) {
    const jobId = job?.id
    if (!jobId || !checksAvailable || startingChecks[id] || activeChecks[id]) return
    startingChecks[id] = true
    delete checkErrors[id]
    try {
      const reply = await post<{ checkId: string }>(checkPath(id), { full })
      if (!mounted || job?.id !== jobId) return
      // A fast check may already have finished and sent its result over SSE.
      if (checks[id]?.id !== reply.checkId || checks[id]?.status === 'running') activeChecks[id] = reply.checkId
      await refreshCheck(id)
    } catch (failure) {
      if (mounted && job?.id === jobId) checkErrors[id] = message(failure, 'Could not start the completeness check.')
    } finally {
      if (mounted && job?.id === jobId) delete startingChecks[id]
    }
  }

  function toggleResult(id: string) {
    expanded = expanded === id ? '' : id
    if (expanded) void refreshCheck(id)
  }

  function currentCheck(id: string) {
    const report = checks[id]
    return !activeChecks[id] || report?.id === activeChecks[id] ? report : undefined
  }

  function checkedCompleteness(report: CheckReport | undefined) {
    const scores = report?.providers.flatMap((provider) => provider.percent === undefined ? [] : [provider.percent])
    return scores?.length ? Math.max(...scores) : undefined
  }

  function completeness(result: Result) {
    return checkedCompleteness(currentCheck(result.id)) ?? result.complete
  }

  function checkProgress(rows: ProviderCheck[]) {
    const total = rows.reduce((sum, row) => sum + row.total, 0)
    return total ? `${Math.round(100 * rows.reduce((sum, row) => sum + row.checked, 0) / total)}%` : ''
  }

  function availabilityTone(percent: number | undefined) {
    if (percent === undefined) return undefined
    if (percent >= 99.5) return 'completed'
    return percent >= 90 ? 'degraded' : 'incomplete'
  }

  function providerSummary(row: ProviderCheck) {
    if (row.error) return row.error
    if (row.percent !== undefined) return `${row.percent.toFixed(1)}% · ${row.present} of ${row.total} present`
    if (row.done) return 'Check finished'
    return `${row.checked} of ${row.total} checked`
  }

  function setEngineFilter(value: string) {
    filter = value
    resultPage = 1
  }

  function setResultsPerPage(value: number) {
    resultsPerPage = value
    resultPage = 1
  }

  function message(failure: unknown, fallback: string) {
    return failure instanceof Error ? failure.message : fallback
  }

  function flash(text: string) {
    notice = text
    clearTimeout(noticeTimer)
    noticeTimer = setTimeout(() => { notice = '' }, 5000)
  }

  function paste(event: ClipboardEvent) {
    const clipboard = event.clipboardData?.getData('text/plain').trim()
    const values = clipboard && linkQuery(clipboard)
    if (!clipboard || !values || busy || target) return
    event.preventDefault()
    sourceUrl = ''
    sourceBoard = ''
    fillFromURL(values, false)
    confirmSend = false
    flash('Filled from nzblnk link')
    void start(clipboard.replace(/^web\+/i, ''))
  }

  function selectGroup(group: string, checked: boolean) {
    if (!configuredGroups) return
    const chosen = configuredGroups.filter((name) => name === group ? checked : selectedGroups.includes(name))
    if (!chosen.length) return
    groups = chosen.length === configuredGroups.length ? [] : chosen
    syncURL()
  }

  async function cancelSearch() {
    if (!job || job.status !== 'running' || cancelling) return
    const id = job.id
    cancelling = true
    error = ''
    try {
      const path = `/api/v1/jobs/${encodeURIComponent(id)}`
      await request<void>(path, { method: 'DELETE' })
      const current = await request<Job>(path)
      if (job?.id === id && job.status === 'running') receive(current)
    } catch (failure) {
      if (job?.id === id && job.status === 'running') error = message(failure, 'Could not cancel the search.')
    } finally {
      cancelling = false
    }
  }

  function edit() {
    editing = true
    confirmSend = false
    syncURL()
    requestAnimationFrame(() => headerInput?.focus())
  }

  function keydown(event: KeyboardEvent) {
    if (event.defaultPrevented || target) return
    if (editing && event.key === 'Enter' && (event.ctrlKey || event.metaKey)) {
      event.preventDefault()
      void start()
      return
    }
    if (!resultsArea || !(event.target instanceof HTMLButtonElement) || !event.target.matches('.result-subject')) return
    const buttons = Array.from(resultsArea.querySelectorAll<HTMLButtonElement>('button.result-subject'))
    const index = buttons.indexOf(event.target)
    const result = displayed[index]
    if (!result) return
    switch (event.key) {
      case 'j': case 'k':
        event.preventDefault()
        buttons[index + (event.key === 'j' ? 1 : -1)]?.focus()
        break
      case 'Enter':
        event.preventDefault()
        if (sabConfigured) openSend(result)
        else void saveResult(result.id)
        break
      case 'c':
        event.preventDefault()
        expanded = result.id
        if (checksAvailable) void runCheck(result.id, false)
        else void refreshCheck(result.id)
        break
      case 'd':
        event.preventDefault()
        void saveResult(result.id)
        break
    }
  }

  async function download(id: string, includePassword = false) {
    const response = await fetch(`/api/v1/results/${encodeURIComponent(id)}/nzb${includePassword ? '?include_password=1' : ''}`)
    if (!response.ok) {
      const body = await response.json().catch(() => null)
      throw new Error(body?.error?.message || 'The NZB could not be downloaded.')
    }
    const disposition = response.headers.get('Content-Disposition') ?? ''
    const encoded = /filename\*=UTF-8''([^;]+)/i.exec(disposition)?.[1]
    const plain = /filename="([^"]+)"|filename=([^;]+)/i.exec(disposition)
    let filename = plain?.[1] ?? plain?.[2]?.trim() ?? 'download.nzb'
    if (encoded) {
      try { filename = decodeURIComponent(encoded) } catch { /* Use the plain filename. */ }
    }
    const link = document.createElement('a')
    link.href = URL.createObjectURL(await response.blob())
    link.download = filename
    link.click()
    setTimeout(() => URL.revokeObjectURL(link.href), 1000)
  }

  async function saveResult(id: string, includePassword = false) {
    const jobId = job?.id
    delete downloadErrors[id]
    try {
      await download(id, includePassword)
    } catch (failure) {
      if (mounted && job?.id === jobId) downloadErrors[id] = message(failure, 'The NZB could not be downloaded.')
    }
  }

  function openSend(result: Result) {
    confirmSend = false
    target = result
  }

  async function refreshCapabilities(signal: AbortSignal) {
    try {
      const available = await request<Capabilities>('/api/v1/capabilities', { signal })
      if (!signal.aborted) capabilities = available
      return available
    } catch {
      if (!signal.aborted && capabilities === undefined) capabilities = null
      return null
    }
  }

  function rememberBoardCategory(board: string, category: string) {
    if (!capabilities) return
    const prefix = board + '='
    const remaining = capabilities.sabAbookCategoryMappings?.filter((rule) => !rule.startsWith(prefix)) ?? []
    capabilities = { ...capabilities, sabAbookCategoryMappings: [...remaining, prefix + category] }
  }

  function showSend(record: Send) {
    rememberSend(record)
    flash(`Sent to ${clientName} as “${record.name}”`)
  }

  function displayDate(value: string) {
    const local = /^(\d{2})\.(\d{2})\.(\d{4})$/.exec(value)
    if (local) return `${local[3]}-${local[2]}-${local[1]}`
    if (/^\d+$/.test(value)) {
      const posted = new Date(Number(value) * 1000)
      return Number.isFinite(posted.getTime()) ? posted.toISOString().slice(0, 10) : ''
    }
    return value.slice(0, 10)
  }

  function size(bytes: number) {
    if (bytes <= 0) return '—'
    const position = Math.min(4, Math.floor(Math.log10(bytes) / 3))
    return `${new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 }).format(bytes / 1000 ** position)} ${['B', 'KB', 'MB', 'GB', 'TB'][position]}`
  }

  function age(posted: number) {
    const days = Math.max(0, Math.floor((Date.now() - posted) / 86400000))
    return days ? `${days} d` : 'Today'
  }

  function resultParts(subject: string) {
    const token = header.trim()
    const index = token ? subject.toLowerCase().indexOf(token.toLowerCase()) : -1
    return index < 0
      ? [subject, '', '']
      : [subject.slice(0, index), subject.slice(index, index + token.length), subject.slice(index + token.length)]
  }

</script>

<svelte:window onpaste={paste} onkeydown={keydown} />

{#snippet checkBadge(result: Result)}
  {@const report = currentCheck(result.id)}
  {@const running = !!(startingChecks[result.id] || activeChecks[result.id])}
  {@const percent = checkedCompleteness(report)}
  {@const tone = report && !running ? report.status === 'failed' ? 'incomplete' : availabilityTone(percent) : undefined}
  {#if checksAvailable || running || report}
    <button
      type="button"
      class="button-ghost check-badge"
      data-tone={tone}
      aria-expanded={expanded === result.id}
      title={report?.providers.map((row) => `${row.provider}: ${providerSummary(row)}`).join('\n') || undefined}
      onclick={() => {
        if (running || report) toggleResult(result.id)
        else {
          expanded = result.id
          void runCheck(result.id, false)
        }
      }}
    >
      {#if running}Checking {checkProgress(report?.providers ?? [])}
      {:else if report?.status === 'failed'}Check failed
      {:else if report && percent !== undefined}{percent.toFixed(1)}%
      {:else if report}View check
      {:else}Check availability
      {/if}
    </button>
  {:else if capabilities?.checksAvailable === false}
    <span class="muted">NNTP required</span>
  {/if}
{/snippet}

{#snippet indexerEstimate(result: Result)}
  {#if result.complete !== undefined && !currentCheck(result.id)}
    <span class="indexer-complete muted">{result.complete}% from indexer</span>
  {/if}
{/snippet}

{#snippet forumSource(post?: string, board?: string)}
  {#if post && /^https:\/\/abook\.link\/d\/[1-9][0-9]{0,19}(\/[1-9][0-9]{0,19})?$/.test(post)}
    <div class="forum-source" role="group" aria-label="Forum source">
      <a href={post} target="_blank" rel="noopener noreferrer">Original post on abook.link</a>
      {#if board && board.length <= 128 && /^[a-z0-9]+(-[a-z0-9]+)*$/.test(board)}
        <a href={`https://abook.link/t/${board}`} target="_blank" rel="noopener noreferrer"><span>Board</span> <code>{board}</code></a>
      {/if}
    </div>
  {/if}
{/snippet}

{#snippet resultAge(postedAt: string)}
  {@const posted = parsePostDate(postedAt)}
  {#if posted !== undefined}
    <time datetime={postedAt} title={`Posted ${postTimestampFormat.format(posted)}`}>{age(posted)}</time>
  {:else}
    —
  {/if}
{/snippet}

{#snippet engineDetails(current: Job)}
  {#key current.id}
    {#if engines.length || Object.keys(current.engines).length}
      <details class="engine-details" open={current.status !== 'done' || !!filter || !!scan?.archive?.match}>
        <summary>Search engines</summary>
        <SearchSweep
          job={current} {engines} {filter} {scan}
          onFilter={setEngineFilter}
        />
      </details>
    {/if}
  {/key}
{/snippet}

<div class="search-page">
  {#if editing}
    <div class="search-intro">
      <h1>Search Usenet</h1>
    </div>
    {#if guideOpen && !job}
      <section class="getting-started" aria-labelledby="getting-started">
        <div>
          <h2 id="getting-started">Get started</h2>
          <p>Paste a Usenet header or NZBLNK to search. Add connections when you want to send downloads or search your provider.</p>
          {#if enabledEngines.length}
            <p class="muted">
              <strong>{enabledEngines.every(({ name }) => publicEngines.has(name)) ? 'Public search engines' : 'Enabled search engines'}</strong>
              <span>{enabledEngines.map(({ name }) => engineName(name)).join(', ')}</span>
            </p>
          {/if}
        </div>
        <div class="guide-actions">
          <button type="button" onclick={dismissGuide}>Start searching</button>
          {#if !checklistRequested}<a class="button-ghost" href="/getting-started">Add a connection</a>{/if}
        </div>
      </section>
      {#if checklistRequested}<SetupChecklist config={setupConfig} {capabilities} {easynewsAvailable} {nzbkingAvailable} />{/if}
    {/if}
    <div class="search-workspace">
    <form class="header-slip search-form" onsubmit={(event) => { event.preventDefault(); void start() }}>
      <div class="header-entry">
        <label class="header-field">
          Header
          <input class="mono" bind:this={headerInput} bind:value={header} oninput={syncURL} maxlength="512" spellcheck="false" autocapitalize="off" autocomplete="off" placeholder="Paste a header" aria-describedby="header-hint" required />
        </label>
        <p id="header-hint" class="muted query-note">Pasting an NZBLNK link fills the form and starts a search.</p>
      </div>
      <div class="query-fields">
        <label><span>Title <small>Optional</small></span> <input bind:value={title} oninput={syncURL} maxlength="512" /></label>
        <label><span>Archive password <small>Optional</small></span> <input type="text" bind:value={password} oninput={syncURL} maxlength="512" autocomplete="off" spellcheck="false" autocapitalize="off" /></label>
      </div>
      {@render forumSource(sourceUrl, sourceBoard)}
      <details class="query-options">
        <summary>Search engine options
          {#if enginesPicked}<span class="selected-count">{applicableEngines.length} selected</span>{/if}
        </summary>
        {#if engines.length}
          <fieldset>
            <legend>Search engines</legend>
            {#each engines as engine (engine.name)}
              {@const needsIndexOrDate = engine.name === 'directsearch' && !directAvailable}
              <label class="inline-checkbox">
                <input
                  type="checkbox"
                  checked={!needsIndexOrDate && selectedEngines.includes(engine.name)}
                  disabled={!engine.enabled || needsIndexOrDate}
                  onchange={(event) => {
                    enginesPicked = true
                    selectedEngines = event.currentTarget.checked
                      ? [...selectedEngines, engine.name]
                      : selectedEngines.filter((name) => name !== engine.name)
                    syncURL()
                  }}
                />
                {engineName(engine.name)}
              </label>
            {/each}
          </fieldset>
        {/if}
        {#if date}
          <p class="muted query-note">Live search date <code>{displayDate(date)}</code></p>
        {:else if engines.some(({ name, enabled }) => name === 'directsearch' && enabled)}
          <p class="muted query-note">{hasIndexedGroup ? 'Direct search uses imported headers in the selected groups.' : needsIndexedHeaders}</p>
        {/if}
        {#if !date && applicableEngines.includes('directsearch')}
          <label class="direct-workers">Direct search workers
            <select bind:value={directWorkers} onchange={syncURL}>
              {#each directWorkerChoices as count (count)}<option value={count}>{count}</option>{/each}
            </select>
          </label>
        {/if}
        <label class="max-results">Max results <small>Optional</small>
          <input
            type="number" min="1" max="10000" step="1" placeholder="Unlimited"
            value={maxResults ?? ''}
            oninput={(event) => {
              const next = event.currentTarget.valueAsNumber
              maxResults = event.currentTarget.value === '' || Number.isNaN(next) ? null : next
              syncURL()
            }}
          />
        </label>
        <p class="muted query-note">Leave empty for no additional cap. Reaching the cap can omit later matches or engine coverage.</p>
        <label class="inline-checkbox"><input type="checkbox" bind:checked={firstHit} onchange={() => { firstHitPicked = true; syncURL() }} /> Stop at first hit</label>
        <div class="group-options">
          <fieldset class="search-group-options">
            <legend>Search groups</legend>
            {#if groupsFromSearch}
              <ul class="group-list" role="list" aria-label="Groups from this search">
                {#each groups as group}
                  <li><code>{group}</code></li>
                {/each}
              </ul>
              {#if configuredGroups}
                <button type="button" class="button-ghost" onclick={() => { groups = []; syncURL() }}>
                  {configuredGroups.length ? 'Use configured groups' : 'Clear group override'}
                </button>
              {/if}
            {:else if groupConfigError}
              <p class="muted query-note">Could not load search groups. <a href="/settings">Open Settings</a>.</p>
            {:else if !configuredGroups}
              <p class="muted query-note">Loading search groups…</p>
            {:else if configuredGroups.length > 1}
              {#each configuredGroups as group (group)}
                <label class="inline-checkbox">
                  <input
                    type="checkbox"
                    checked={selectedGroups.includes(group)}
                    disabled={selectedGroups.length === 1 && selectedGroups[0] === group}
                    onchange={(event) => selectGroup(group, event.currentTarget.checked)}
                  />
                  <code>{group}</code>
                </label>
              {/each}
              <p class="muted query-note">{selectedGroups.length} of {configuredGroups.length} selected. Keep at least one group.</p>
            {:else if configuredGroups.length === 1}
              <p class="query-note"><code>{configuredGroups[0]}</code></p>
            {:else}
              <p class="muted query-note">Add search groups under <a href="/settings">Settings</a> → Direct search.</p>
            {/if}
          </fieldset>
          <label class="inline-checkbox">
            <input type="checkbox" bind:checked={limitGroups} disabled={!hasGroupChoices && !limitGroups} onchange={syncURL} aria-describedby="limit-groups-note" />
            Limit indexers to search groups
          </label>
          <p class="muted query-note group-limit-note" id="limit-groups-note">
            {#if hasGroupChoices}Limits NZBIndex and BinSearch to your search groups. Easynews and NZBKing are skipped.
            {:else}Choose or configure a search group to use this limit.
            {/if}
          </p>
        </div>
      </details>
      <div class="form-actions">
        <button class="button-action" type="submit" disabled={busy}>{busy ? 'Starting search…' : 'Search'}</button>
      </div>
    </form>
    <aside class="search-shortcuts" aria-labelledby="search-shortcuts-title">
      <h2 id="search-shortcuts-title">Search shortcuts</h2>
      <a class="shortcut-link" href="/user-script">
        <strong>Install abook.link userscript</strong>
        <span>Add a search button to abook.link releases.</span>
      </a>
      <details class="search-url-help">
        <summary>Search from a URL</summary>
        <p>Open a URL on this server to start a search. Only the header is required.</p>
        <div class="url-examples">
          <code>/search?header=EXAMPLE123</code>
          <code>/search?header=EXAMPLE%20POST&amp;title=Example%20Book&amp;password=sample</code>
        </div>
        <p>Use <code>%20</code> for a space and <code>%2B</code> for a literal plus sign.</p>
        <p>Add <code>&amp;auto=0</code> to prefill the form and review it before searching.</p>
      </details>
      {#if capabilities && (!sabConfigured || !checksAvailable)}
        <p class="muted connection-hint"><a href={checklistRequested && guideOpen ? "#optional-setup" : "/getting-started"}>Set up optional connections</a> to send NZBs or check article availability.</p>
      {/if}
    </aside>
    </div>
  {:else if job}
    {@const hasTitle = !!job.query.title && job.query.title !== job.query.header}
    <div class="header-slip query-summary">
      <div>
        <h1 class:mono={!hasTitle}>{hasTitle ? job.query.title : job.query.header}</h1>
        {#if hasTitle}<p>Usenet header <code>{job.query.header}</code></p>{/if}
        {@render forumSource(job.query.sourceUrl, job.query.sourceBoard)}
        {#if job.query.limitGroups}
          <p>Limited to <code>{job.query.groups?.join(', ')}</code></p>
        {/if}
      </div>
      <div class="form-actions">
        <button type="button" class="button-ghost" onclick={() => edit()}>Edit</button>
        {#if job.status === 'running'}
          <button type="button" onclick={cancelSearch} disabled={cancelling}>Cancel search</button>
        {:else}
          <button type="button" onclick={repeatSearch} disabled={busy}>Search again</button>
        {/if}
      </div>
    </div>
    {#if !noMatches}{@render engineDetails(job)}{/if}
  {/if}

  {#if searchError}
    <div class="search-error" role="alert">
      <EnvironmentText text={searchError} />
      {#if error}<button type="button" class="button-ghost" onclick={() => { error = '' }}>Dismiss</button>{/if}
    </div>
  {/if}

  {#if job}
    <section id="results" class="results" aria-label="Search results" tabindex="-1" bind:this={resultsArea}>
      {#if confirmSend && job.status !== 'running' && job.results.length > 0}
        {#if sabConfigured}
          <div class="search-notice">
            <p>Review the result before sending it to {clientName}.</p>
            <button type="button" onclick={() => {
              const result = job?.results.find(({ id }) => id === job?.hit?.resultId) ?? job?.results[0]
              if (result) openSend(result)
            }}>Review send</button>
          </div>
        {:else if capabilities === null}
          <p class="search-notice">Could not check the {clientName} connection. You can download the NZB.</p>
        {/if}
      {/if}
      {#if job.results.length}
        {#if capabilities?.sabConfigured === false}
          <div class="search-notice">
            <p>Download the NZB for manual import, or <a href="/settings">connect {clientName}</a> to send it from nzb-scout.</p>
          </div>
        {/if}
        {#if job.resultsTruncated}
          <div class="search-notice" role="status">
            <p>The maximum result limit{job.query.maxResults ? ` (${job.query.maxResults})` : ''} was reached. Additional matches or engine coverage may be missing.</p>
          </div>
        {/if}
        <div class="results-toolbar">
          <h2>{shown.length} {shown.length === 1 ? 'post' : 'posts'} found</h2>
          <div class="results-tools">
            {#if filter && shown.length}
              <button type="button" class="button-ghost" aria-label={`Clear ${engineName(filter)} filter`} onclick={() => setEngineFilter('')}>{engineName(filter)} ×</button>
            {/if}
            <label>Sort
              <select bind:value={sort}>
                <option value="newest">Newest</option>
                <option value="size">Size</option>
                <option value="files">Files</option>
                <option value="complete">Completeness</option>
              </select>
            </label>
          </div>
        </div>
        {#if filter && !shown.length}
          <p class="empty-state">This engine has no matches. <button class="button-ghost" type="button" onclick={() => setEngineFilter('')}>Clear filter</button></p>
        {:else}
          <table class="result-table">
            <thead>
              <tr><th scope="col">Subject</th><th scope="col">Size</th><th scope="col">Files</th><th scope="col">Age</th><th scope="col">Availability</th><th scope="col">Actions</th></tr>
            </thead>
            <tbody>
              {#each displayed as result (result.id)}
                {@const parts = resultParts(result.subject)}
                {@const record = sent[result.id]}
                <tr>
                  <td>
                    <button class="result-subject mono" type="button" aria-expanded={expanded === result.id} onclick={() => toggleResult(result.id)}>
                      {parts[0]}{#if parts[1]}<mark>{parts[1]}</mark>{/if}{parts[2]}
                    </button>
                    {#if result.engines.length}
                      <div class="result-sources">
                        <EngineBadges engines={result.engines} label="Engines that found this result" />
                        {#if result.engines.length > 1}<p class="merged-result muted">Combined using matching message IDs</p>{/if}
                      </div>
                    {/if}
                    <p class="mobile-result-meta muted">{size(result.size)}, {result.files} files, {@render resultAge(result.postedAt)}</p>
                  </td>
                  <td class="desktop-result-meta">{size(result.size)}</td>
                  <td class="desktop-result-meta">{result.files}</td>
                  <td class="desktop-result-meta">{@render resultAge(result.postedAt)}</td>
                  <td class="desktop-result-meta">
                    {@render checkBadge(result)}
                    {@render indexerEstimate(result)}
                  </td>
                  <td class="result-actions">
                    {#if sabConfigured}
                      <button type="button" class="button-primary" onclick={() => openSend(result)}>Send to {clientName}</button>
                      <button type="button" class="button-ghost" onclick={() => saveResult(result.id)}>Download NZB</button>
                    {:else}
                      <button type="button" class="button-primary" onclick={() => saveResult(result.id)}>Download NZB</button>
                    {/if}
                    <div class="mobile-check">
                      {@render checkBadge(result)}
                      {@render indexerEstimate(result)}
                    </div>
                    {#if downloadErrors[result.id]}
                      <div class="download-error" role="alert">
                        <EnvironmentText text={downloadErrors[result.id]} />
                        <button type="button" class="button-ghost" onclick={() => { delete downloadErrors[result.id] }}>Dismiss</button>
                      </div>
                    {/if}
                    {#if record}
                      <span class="status-pill" data-status={status[record.nzoId]?.status ?? record.status}>{sabStatusLabel(status[record.nzoId]?.status ?? record.status, status[record.nzoId]?.percent)}</span>
                    {/if}
                  </td>
                </tr>
                {#if expanded === result.id}
                  {@const report = currentCheck(result.id)}
                  {@const running = !!(startingChecks[result.id] || activeChecks[result.id])}
                  <tr class="result-details">
                    <td colspan="6">
                      <div>
                        <span>{result.poster || 'Poster unavailable'}</span>
                        {#if result.groups?.length}<span class="mono">{result.groups.join(', ')}</span>{/if}
                        {#if !sabConfigured}
                          <button type="button" class="button-ghost" onclick={() => saveResult(result.id, true)}>Download with password in filename</button>
                        {/if}
                      </div>
                      <section class="result-check" aria-label="Completeness check">
                        {#if report}
                          <p class="muted">{report.full ? 'Full check' : 'Sample check'}</p>
                          <ul class="provider-checks">
                            {#each report.providers as row (row.provider)}
                              <li>
                                <strong>{row.provider}</strong>
                                <progress data-tone={row.error ? 'incomplete' : row.done ? availabilityTone(row.percent) : undefined} max={row.total || undefined} value={row.total ? (row.done && !row.error ? row.present : row.checked) : undefined} aria-label={row.done && !row.error ? `Available articles on ${row.provider}` : `Articles checked on ${row.provider}`}></progress>
                                <span class:check-failed={!!row.error}>{providerSummary(row)}</span>
                              </li>
                            {/each}
                          </ul>
                        {/if}
                        {#if checkErrors[result.id]}<p class="check-failed" role="alert"><EnvironmentText text={checkErrors[result.id]} /></p>{/if}
                        {#if checksAvailable}
                          <div>
                            <button type="button" class="button-ghost" onclick={() => runCheck(result.id, false)} disabled={running}>Check sample</button>
                            <button type="button" class="button-ghost" onclick={() => runCheck(result.id, true)} disabled={running}>Check all segments</button>
                          </div>
                        {:else if capabilities?.checksAvailable === false}
                          <p class="muted"><a href="/settings">Set up an NNTP provider</a> to check completeness.</p>
                        {:else if capabilities === null}
                          <p class="muted">Could not check which providers are available.</p>
                        {/if}
                      </section>
                    </td>
                  </tr>
                {/if}
              {/each}
            </tbody>
          </table>
          {#if resultPageCount > 1}
            <div class="results-pagination">
              <p>Showing {firstResultIndex + 1}–{lastResultIndex} of {shown.length} {shown.length === 1 ? 'post' : 'posts'}</p>
              <div class="results-page-controls">
                <label>Per page
                  <select value={resultsPerPage} onchange={(event) => setResultsPerPage(Number(event.currentTarget.value))}>
                    {#each resultPageSizes as size (size)}<option value={size}>{size}</option>{/each}
                  </select>
                </label>
                <button type="button" class="button-ghost" disabled={currentResultPage === 1} onclick={() => { resultPage = currentResultPage - 1 }}>Previous</button>
                <span>Page {currentResultPage} of {resultPageCount}</span>
                <button type="button" class="button-ghost" disabled={currentResultPage === resultPageCount} onclick={() => { resultPage = currentResultPage + 1 }}>Next</button>
              </div>
            </div>
          {/if}
        {/if}
      {:else if job.status === 'running'}
        <p class="empty-state" role="status">Searching for posts…</p>
      {:else if job.status === 'cancelled'}
        <p class="empty-state" role="status">Search cancelled.</p>
      {:else if job.status === 'done'}
        <div class="empty-outcome">
          <div>
            <h2>No matching posts</h2>
            <p>Review the engine results or try another header.</p>
          </div>
        </div>
      {/if}
    </section>
  {/if}
  {#if !editing && noMatches && job}{@render engineDetails(job)}{/if}

  {#if target}
    {@const board = job?.query.sourceBoard}
    <SendDrawer
      result={target}
      initialName={job?.query.title || title || header}
      initialPassword={password}
      initialCategory={category}
      {board}
      mappedCategory={board
        ? capabilities?.sabAbookCategoryMappings?.find((rule) => rule.startsWith(board + '='))?.slice(board.length + 1)
        : undefined}
      canRememberBoard={capabilities?.sabCanRememberBoard}
      {clientName}
      closable={!!job?.query.sourceUrl}
      {refreshCapabilities}
      onRemember={rememberBoardCategory}
      defaultCategory={capabilities?.sabDefaultCategory}
      visibleCategories={capabilities?.sabVisibleCategories}
      onClose={() => { target = null }}
      onSent={showSend}
      {download}
    />
  {/if}
  {#if notice}<p class="toast" role="status">{notice}</p>{/if}
</div>

<style>
  .search-page { min-width: 0; gap: clamp(1rem, 3vw, 1.75rem); }
  .search-intro { padding-block: clamp(.25rem, 1vw, .75rem) 0; }
  .search-intro h1 { margin: 0; font-size: var(--t-mark, 2.3rem); }
  .getting-started {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: .75rem 1.5rem;
    padding: 1rem;
    border: 1px solid var(--line);
    border-radius: var(--panel-radius);
    background: var(--petrol-raised);
  }
  .getting-started h2 { margin-block: 0 .375rem; }
  .getting-started p { margin-block: .25rem 0; }
  .getting-started p strong { margin-inline-end: .375rem; }
  .guide-actions { display: flex; flex-wrap: wrap; gap: .375rem; }
  .search-workspace { display: grid; align-items: start; gap: clamp(1rem, 2vw, 1.5rem); }
  .search-form { border-block-start: .22rem solid var(--action); }
  .search-shortcuts { min-inline-size: 0; padding: 1rem; border: 1px solid var(--line); border-radius: var(--panel-radius); background: linear-gradient(155deg, color-mix(in oklch, var(--action) 9%, var(--petrol-raised)), var(--petrol-raised) 75%); }
  .search-shortcuts h2 { margin: 0 0 .75rem; }
  :global(:root[data-theme="light"]) .search-shortcuts { background: var(--petrol-raised); }
  .shortcut-link { display: grid; gap: .25rem; padding: .625rem .75rem; border: 1px solid var(--line); border-radius: .5rem; background: var(--action-wash); text-decoration: none; }
  .shortcut-link strong { color: var(--action); text-decoration: underline; text-underline-offset: .2em; }
  .shortcut-link span, .connection-hint { color: var(--lichen); font-size: var(--t-small); }
  .connection-hint { margin: .625rem 0 0; }
  .search-url-help { margin-block-start: .5rem; }
  .search-url-help summary { min-block-size: 2.75rem; width: fit-content; align-content: center; cursor: pointer; }
  .search-url-help summary::marker, .query-options summary::marker { color: var(--timeline); }
  .search-url-help p { margin-block: .5rem; color: var(--lichen); }
  .url-examples { display: grid; gap: .25rem; }
  .url-examples code { padding: .4rem .5rem; border-radius: .375rem; background: var(--surface-subtle); overflow-wrap: anywhere; }
  .header-slip { padding: clamp(1rem, 3vw, 1.75rem); }
  .header-field, .query-fields label { display: grid; gap: .375rem; min-width: 0; }
  .header-field { min-block-size: 0; font: 650 var(--t-base)/1.4 var(--sans); }
  .header-field input { padding: .625rem .75rem; font-size: var(--t-hero, 1.8rem); font-weight: 500; }
  .query-fields { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 1rem; }
  .forum-source { display: flex; flex-wrap: wrap; gap: .25rem 1rem; font-size: var(--t-small); }
  .forum-source a { overflow-wrap: anywhere; }
  .forum-source span { color: var(--lichen); }
  .query-summary .forum-source { margin-block-start: .5rem; }
  .query-fields input, .header-field input { width: 100%; min-width: 0; }
  .query-fields small { margin-inline-start: .25rem; font-weight: 400; }
  .query-note { margin: .375rem 0 0; font-size: var(--t-small); overflow-wrap: anywhere; }
  .query-options { padding-inline: .75rem; border: 1px solid var(--line); border-radius: .5rem; background: var(--surface-subtle); }
  .query-options[open] { padding-block-end: .5rem; }
  .selected-count { margin-inline-start: .375rem; padding: .125rem .4rem; border-radius: 1rem; background: var(--action-wash); color: var(--action); font-size: var(--t-small); }
  summary { padding-block: .5rem; font-weight: 600; }
  fieldset { display: flex; flex-wrap: wrap; gap: 0 1rem; margin-block-end: .25rem; }
  .inline-checkbox { display: inline-flex; align-items: center; gap: .375rem; min-height: 2.75rem; }
  .group-options { border-block-start: 1px solid var(--line); padding-block-start: .5rem; }
  .search-group-options { display: grid; gap: .25rem; }
  .search-group-options legend { font-weight: 600; }
  .search-group-options .inline-checkbox { display: flex; padding-inline: .25rem; }
  .search-group-options input[type='checkbox'] { width: auto; flex: none; }
  .search-group-options code { overflow-wrap: anywhere; }
  .search-group-options button { justify-self: start; }
  .group-limit-note { margin-block: 0 .5rem; }
  .group-list { display: grid; gap: .25rem; padding: 0; margin: .375rem 0; list-style: none; }
  .query-summary { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; padding-block: clamp(1rem, 2vw, 1.5rem); }
  .query-summary > div { min-width: 0; }
  .query-summary h1 { margin: 0; font-size: clamp(1.2rem, 2vw, 1.65rem); overflow-wrap: anywhere; }
  .query-summary p { margin-block: .375rem 0; color: var(--lichen); overflow-wrap: anywhere; }
  .query-summary { border-inline-start: .2rem solid var(--action); }
  .direct-workers { display: flex; align-items: center; gap: .75rem; margin-block: .5rem; }
  .engine-details { border: 1px solid var(--line); border-radius: var(--panel-radius); background: var(--petrol-raised); }
  .engine-details summary { padding: .75rem 1rem; min-block-size: 2.75rem; font-weight: 700; cursor: pointer; }
  .engine-details summary::marker { color: var(--lichen); }
  .form-actions, .results-toolbar, .results-tools, .result-actions, .search-notice { display: flex; align-items: center; gap: .5rem; flex-wrap: wrap; }
  .form-actions { justify-content: end; }
  .search-form .button-action { min-inline-size: 7rem; }
  .results { border: 1px solid var(--line); border-radius: var(--panel-radius); background: var(--petrol-raised); box-shadow: var(--shadow-panel); }
  .results:empty { border: 0; box-shadow: none; }
  .results-toolbar { justify-content: space-between; padding: .875rem clamp(.875rem, 2vw, 1.25rem); }
  .results-toolbar label { display: flex; align-items: center; gap: .5rem; color: var(--lichen); }
  .results-toolbar h2 { margin: 0; }
  .result-table { width: 100%; border-collapse: collapse; }
  .results-pagination { display: flex; align-items: center; justify-content: space-between; gap: .5rem 1rem; flex-wrap: wrap; padding: .75rem clamp(.875rem, 2vw, 1.25rem); border-top: 1px solid var(--line); }
  .results-pagination p { margin: 0; color: var(--lichen); }
  .results-page-controls { display: flex; align-items: center; justify-content: flex-end; gap: .5rem .75rem; flex-wrap: wrap; }
  .results-page-controls label { display: flex; align-items: center; gap: .5rem; color: var(--lichen); }
  .max-results { display: grid; gap: .35rem; margin-block: .75rem .25rem; }
  .max-results input { max-width: 10rem; }
  .result-table thead th { background: var(--surface-subtle); }
  .result-table td, .result-table th { text-align: left; padding: .625rem clamp(.5rem, 1.5vw, 1.25rem); border-top: 1px solid var(--line); border-bottom: 0; }
  .result-table tbody tr:not(.result-details):focus-within { background: var(--action-wash); }
  .result-table .desktop-result-meta { white-space: nowrap; }
  .result-subject { text-align: left; border: 0; background: transparent; padding-inline: 0; overflow-wrap: anywhere; white-space: normal; }
  .result-subject mark { background: transparent; color: inherit; text-decoration: underline var(--action); text-underline-offset: .2em; }
  .result-sources { margin-block-end: .25rem; }
  .merged-result { margin: .25rem 0 0; font-size: var(--t-small); }
  .result-details { background: var(--surface-subtle); }
  .result-details div { display: flex; align-items: center; flex-wrap: wrap; gap: .25rem .875rem; overflow-wrap: anywhere; }
  .result-check { margin-block-start: .5rem; }
  .result-check p { margin: .5rem 0; }
  .provider-checks { list-style: none; padding: 0; margin: 0 0 .5rem; }
  .provider-checks li { display: flex; align-items: center; flex-wrap: wrap; gap: .25rem .75rem; margin-block: .25rem; overflow-wrap: anywhere; }
  .provider-checks progress { accent-color: var(--timeline); max-width: 100%; }
  .provider-checks progress[data-tone="completed"] { accent-color: var(--verdigris); }
  .provider-checks progress[data-tone="degraded"] { accent-color: var(--sodium); }
  .provider-checks progress[data-tone="incomplete"] { accent-color: var(--signal); }
  .check-failed, .check-badge[data-tone="incomplete"] { color: var(--signal-text); }
  .check-badge[data-tone="degraded"] { border: 1px dashed currentColor; color: var(--sodium-text); }
  .check-badge[data-tone="completed"] { color: var(--verdigris); }
  .indexer-complete { display: block; font-size: var(--t-small); }
  .mobile-check { display: none; }
  .result-table td.result-actions { display: table-cell; }
  .result-actions button { margin-block: .125rem; }
  .download-error { grid-column: 1 / -1; margin-block-start: .375rem; color: var(--signal-text); overflow-wrap: anywhere; }
  .result-actions span { margin-block-start: .375rem; }
  .status-pill { display: inline-block; padding: .15rem .6rem; border: 1px solid var(--line); border-radius: 2rem; white-space: nowrap; }
  .status-pill[data-status="failed"] { border-color: var(--signal); }
  .mobile-result-meta { display: none; }
  .search-error { margin-block: .75rem; padding: .5rem .75rem; border-inline-start: .2rem solid var(--signal); }
  .search-notice { padding: .75rem 1rem; border-block-end: 1px solid var(--line); }
  .search-notice p { margin: 0; }
  .empty-state { min-height: 2.75rem; margin: 0; padding: 1rem; }
  .empty-outcome { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 1rem; padding: clamp(1rem, 2.5vw, 1.75rem); border-radius: inherit; background: linear-gradient(110deg, var(--surface-subtle), var(--petrol-raised) 75%); }
  .empty-outcome h2 { margin: 0 0 .375rem; }
  .empty-outcome p { margin: 0; color: var(--lichen); }
  .toast { position: fixed; inset: auto auto 1rem 1rem; max-width: min(32rem, calc(100% - 2rem)); padding: .75rem 1rem; margin: 0; background: var(--petrol-raised); border: 1px solid var(--line); border-radius: 6px; z-index: 2; }
  @media (min-width: 1024px) {
    .search-workspace { grid-template-columns: minmax(0, 1fr) minmax(16rem, 28%); }
  }
  @media (max-width: 767px) {
    .query-fields { grid-template-columns: 1fr; }
    .result-table, .result-table tbody, .result-table tr, .result-table td { display: block; }
    .result-table thead { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
    .result-table .desktop-result-meta { display: none; }
    .result-table td.result-actions { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: .375rem; }
    .result-actions > .button-primary { grid-column: 1 / -1; }
    .result-actions button { padding-inline: .45rem; }
    .result-actions .status-pill { grid-column: 1 / -1; justify-self: start; }
    .result-table tbody td { border: 0; padding: .25rem .875rem; }
    .result-table tbody tr { border-block-start: 1px solid var(--line); padding-block: .5rem; }
    .mobile-result-meta { display: block; margin: 0 0 .25rem; }
    .mobile-check { display: block; }
    .mobile-check:empty { display: none; }
    .mobile-check button { width: 100%; }
    .toast { inset: 1rem 1rem auto; }
  }
  @media (max-width: 639px) {
    .header-field input { font-size: clamp(1.25rem, 5vw, 1.55rem); }
    .search-form .button-action { width: 100%; }
  }
</style>
