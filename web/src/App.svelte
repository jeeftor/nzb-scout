<script lang="ts">
  import { onMount } from 'svelte';
  import logo from '../../assets/logo.svg?raw';
  import { request } from './lib/api';
  import { userscriptUpdateAvailable } from './lib/userscript';
  import { embedded, postToEmbedder } from './lib/embed';
  import type { paths } from './lib/schema';
  import ProgressRing from './components/ProgressRing.svelte';
  import Search from './routes/Search.svelte';
  import Abook from './routes/Abook.svelte';
  import History from './routes/History.svelte';
  import Headers from './routes/Headers.svelte';
  import Settings from './routes/Settings.svelte';
  import UserScript from './routes/UserScript.svelte';

  type Theme = 'light' | 'dark';
  type Version = paths['/version']['get']['responses'][200]['content']['application/json'];
  type ArchiveActivity = paths['/api/v1/header-archive/activity']['get']['responses'][200]['content']['application/json'];
  const url = new URL(window.location.href);
  const tabs = [
    { path: '/search', label: 'NZB Search' },
    { path: '/abook', label: 'abook.link' },
    { path: '/history', label: 'History' },
    { path: '/headers', label: 'Headers' },
    { path: '/settings', label: 'Settings' },
    { path: '/user-script', label: 'User Script' },
  ];
  const page = tabs.find(({ path }) => path === url.pathname)?.path ?? '/search';
  const canAutoSend = document.querySelector<HTMLMetaElement>('meta[name="nzb-scout-auto-send"]')?.content === '1';
  const system = window.matchMedia('(prefers-color-scheme: light)');
  const storageKey = 'nzb-scout.theme';
  const userscriptVersionKey = 'nzb-scout.userscript-version';

  function savedTheme(): Theme | undefined {
    try {
      const saved = localStorage.getItem(storageKey);
      if (saved === 'dark' || saved === 'light') return saved;
    } catch {
      // Storage can be unavailable in a restricted browsing context.
    }
  }

  let preference = $state<Theme | undefined>(savedTheme());
  let systemTheme = $state<Theme>(system.matches ? 'light' : 'dark');
  let version = $state<Version | null>();
  let archiveActivity = $state<ArchiveActivity>();
  let installedUserscriptVersion = $state<string>();
  let reportedUserscriptVersion = $state<string>();
  let userscriptCheckReady = $state(false);
  const userscriptMissing = $derived(userscriptCheckReady && !reportedUserscriptVersion);
  const hasUserscriptUpdate = $derived(userscriptUpdateAvailable(reportedUserscriptVersion ?? installedUserscriptVersion));
  const archiveRunning = $derived(archiveActivity?.enabled && archiveActivity.running);
  const archivePercent = $derived.by(() => {
    const progress = archiveActivity?.progress;
    if (!archiveRunning || !progress || progress.targetPositions <= 0) return;
    return Math.min(100, Math.floor(100 * (progress.processedPositions / progress.targetPositions)));
  });
  const archiveDescription = $derived(archivePercent === undefined
    ? 'Archiving headers'
    : `Archiving headers, ${archivePercent}% of positions processed`);
  const theme = $derived(preference ?? systemTheme);

  $effect(() => {
    document.documentElement.dataset.theme = theme;
  });

  function rememberUserscriptVersion(installed: string) {
    reportedUserscriptVersion = installed;
    installedUserscriptVersion = installed;
    try { localStorage.setItem(userscriptVersionKey, installed); } catch {
      // The version is still known for this page.
    }
  }

  onMount(() => {
    if (embedded) {
      postToEmbedder('ready');
      let reportedAddress = '';
      const reportNavigation = () => {
        const address = location.pathname + location.search;
        if (address === reportedAddress) return;
        reportedAddress = address;
        postToEmbedder('navigate', address);
      };
      reportNavigation();
      for (const method of ['pushState', 'replaceState'] as const) {
        const original = history[method];
        history[method] = function (...args: Parameters<typeof original>) {
          const result = original.apply(this, args);
          reportNavigation();
          return result;
        };
      }
      window.addEventListener('popstate', reportNavigation);
    }
    try { installedUserscriptVersion = localStorage.getItem(userscriptVersionKey) ?? undefined; } catch {
      // The installed script can still report directly.
    }
    const root = document.documentElement;
    const readUserscriptVersion = () => {
      const installed = root.dataset.nzbScoutUserscriptVersion;
      if (installed) rememberUserscriptVersion(installed);
    };
    const userscriptObserver = new MutationObserver(readUserscriptVersion);
    userscriptObserver.observe(root, { attributes: true, attributeFilter: ['data-nzb-scout-userscript-version'] });
    readUserscriptVersion();
    const userscriptTimer = page === '/user-script'
      ? setTimeout(() => { userscriptCheckReady = true; }, 1000)
      : undefined;

    function syncUserscriptVersion(event: StorageEvent) {
      if (event.key === userscriptVersionKey) installedUserscriptVersion = event.newValue ?? undefined;
    }
    window.addEventListener('storage', syncUserscriptVersion);

    const pending = new AbortController();
    const signal = pending.signal;
    void request<Version>('/version', { signal }).then((info) => { version = info; })
      .catch(() => { if (!signal.aborted) version = null; });
    let archiveTimer: ReturnType<typeof setTimeout>;
    let archiveEnabled: boolean | undefined;
    async function readArchiveActivity() {
      try {
        const activity = await request<ArchiveActivity>('/api/v1/header-archive/activity', { signal });
        if (signal.aborted) return;
        archiveActivity = activity;
        archiveEnabled = activity.enabled;
      } catch {
        if (!signal.aborted) archiveActivity = undefined;
      } finally {
        if (!signal.aborted && archiveEnabled !== false) archiveTimer = setTimeout(readArchiveActivity, 5000);
      }
    }
    void readArchiveActivity();
    const update = (event: MediaQueryListEvent) => { systemTheme = event.matches ? 'light' : 'dark'; };
    system.addEventListener('change', update);
    return () => {
      userscriptObserver.disconnect();
      clearTimeout(userscriptTimer);
      window.removeEventListener('storage', syncUserscriptVersion);
      pending.abort();
      clearTimeout(archiveTimer);
      system.removeEventListener('change', update);
    };
  });

  function toggleTheme() {
    preference = theme === 'light' ? 'dark' : 'light';
    try { localStorage.setItem(storageKey, preference); } catch {
      // The selected theme still applies to this page.
    }
  }
</script>

<a class="skip-link" href="#main-content">Skip to content</a>
{#if !embedded}
<header class="app-bar">
  <div class="app-bar-inner">
    <a class="app-brand" href="/">
      <span class="app-brand-icon" aria-hidden="true">{@html logo}</span>
      <span class="brand-copy">
        <span>nzb-scout</span>
        {#if version}
          <small class="brand-version">
            {version.version === 'dev' && version.commit && version.commit !== 'unknown'
              ? `Dev build ${version.commit.slice(0, 12)}`
              : `Version ${version.version}`}
          </small>
        {:else if version === null}
          <small class="brand-version">Version unavailable</small>
        {/if}
      </span>
    </a>
    <nav class="app-nav" aria-label="Main navigation">
      {#each tabs as { path, label } (path)}
        {@const archiving = path === '/headers' && !!archiveRunning}
        {@const scriptMissing = path === '/user-script' && userscriptMissing}
        {@const scriptUpdate = path === '/user-script' && hasUserscriptUpdate && !scriptMissing}
        <a href={path} aria-current={page === path ? 'page' : undefined}
          class:archiving aria-describedby={archiving ? 'archive-active' : scriptMissing ? 'userscript-missing' : scriptUpdate ? 'userscript-update' : undefined}>
          {label}
          {#if archiving}
            <ProgressRing percent={archivePercent} title={archiveDescription} decorative />
          {:else if scriptMissing}
            <span class="userscript-warning" title="Userscript not detected" aria-hidden="true">!</span>
          {:else if scriptUpdate}
            <span class="userscript-update-dot" title="Userscript update available" aria-hidden="true"></span>
          {/if}
        </a>
      {/each}
    </nav>
    {#if userscriptMissing}
      <span id="userscript-missing" class="nav-description">Userscript not detected</span>
    {:else if hasUserscriptUpdate}
      <span id="userscript-update" class="nav-description">Userscript update available</span>
    {/if}
    <span id="archive-active" class="archive-announcement">{archiveRunning ? archiveDescription : ''}</span>
    <span class="archive-announcement" role="status">{archiveRunning ? 'Archiving headers' : ''}</span>
    <button class="theme-toggle" type="button" onclick={toggleTheme}>
      {theme === 'dark' ? 'Light theme' : 'Dark theme'}
    </button>
  </div>
</header>
{/if}

<main class="app-main" id="main-content" tabindex="-1" class:embedded>
  {#if page === '/history'}
    <History />
  {:else if page === '/abook'}
    <Abook />
  {:else if page === '/headers'}
    <Headers />
  {:else if page === '/settings'}
    <Settings {version} />
  {:else if page === '/user-script'}
    <UserScript reportedVersion={reportedUserscriptVersion} detectionReady={userscriptCheckReady}
      onInstalledVersion={rememberUserscriptVersion} />
  {:else}
    <Search {url} {canAutoSend} />
  {/if}
</main>

<style>
  .app-brand { min-inline-size: 0; }
  .app-nav a.archiving { gap: .375rem; }
  @media (max-width: 799px) {
    .app-nav a.archiving { flex-direction: column; gap: .0625rem; padding-block: .125rem; }
  }

  @media (max-width: 639px) {
    .app-nav a.archiving { padding-inline: 0; font-size: .875rem; }
  }

  .userscript-update-dot {
    flex: none;
    inline-size: .4375rem;
    block-size: .4375rem;
    border-radius: 50%;
    background: var(--sodium-text);
    margin-inline-start: .25rem;
  }
  .userscript-warning {
    display: inline-grid;
    place-items: center;
    flex: none;
    inline-size: .875rem;
    block-size: .875rem;
    margin-inline-start: .25rem;
    border: 1px solid currentColor;
    border-radius: 50%;
    color: var(--sodium-text);
    font-size: .625rem;
    line-height: 1;
  }
  .archive-announcement, .nav-description {
    position: absolute;
    inline-size: 1px;
    block-size: 1px;
    clip-path: inset(50%);
    overflow: hidden;
    white-space: nowrap;
  }
  .app-brand-icon :global(svg) { display: block; }
  .brand-copy { display: grid; min-inline-size: 0; gap: .1875rem; line-height: 1.1; }
  .brand-version { color: var(--bone); font-size: .75rem; font-weight: 650; letter-spacing: normal; white-space: normal; overflow-wrap: anywhere; }

  @media (prefers-reduced-motion: no-preference) {
    .app-brand:is(:hover, :focus-visible) .app-brand-icon :global(.radar-sweep) {
      transform-origin: 50% 50%;
      animation: radar-turn 1s ease-in-out;
    }
  }

  @keyframes radar-turn {
    to { transform: rotate(360deg); }
  }
</style>
