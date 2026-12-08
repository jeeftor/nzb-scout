<script lang="ts">
  import { onMount } from 'svelte';
  import logo from '../../assets/logo.svg?raw';
  import { request } from './lib/api';
  import type { paths } from './lib/schema';
  import Search from './routes/Search.svelte';
  import History from './routes/History.svelte';
  import Headers from './routes/Headers.svelte';
  import Settings from './routes/Settings.svelte';
  import UserScript from './routes/UserScript.svelte';

  type Theme = 'light' | 'dark';
  type Version = paths['/version']['get']['responses'][200]['content']['application/json'];
  const url = new URL(window.location.href);
  const tabs = [
    { path: '/search', label: 'Search' },
    { path: '/history', label: 'History' },
    { path: '/headers', label: 'Headers' },
    { path: '/settings', label: 'Settings' },
    { path: '/user-script', label: 'User Script' },
  ];
  const page = tabs.find(({ path }) => path === url.pathname)?.path ?? '/search';
  const canAutoSend = document.querySelector<HTMLMetaElement>('meta[name="nzb-scout-auto-send"]')?.content === '1';
  const system = window.matchMedia('(prefers-color-scheme: light)');
  const storageKey = 'nzb-scout.theme';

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
  const theme = $derived(preference ?? systemTheme);

  $effect(() => {
    document.documentElement.dataset.theme = theme;
  });

  onMount(() => {
    const pending = new AbortController();
    const signal = pending.signal;
    void request<Version>('/version', { signal }).then((info) => { version = info; })
      .catch(() => { if (!signal.aborted) version = null; });
    const update = (event: MediaQueryListEvent) => { systemTheme = event.matches ? 'light' : 'dark'; };
    system.addEventListener('change', update);
    return () => {
      pending.abort();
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
        <a href={path} aria-current={page === path ? 'page' : undefined}>{label}</a>
      {/each}
    </nav>
    <button class="theme-toggle" type="button" onclick={toggleTheme}>
      {theme === 'dark' ? 'Light theme' : 'Dark theme'}
    </button>
  </div>
</header>

<main class="app-main" id="main-content" tabindex="-1">
  {#if page === '/history'}
    <History />
  {:else if page === '/headers'}
    <Headers />
  {:else if page === '/settings'}
    <Settings {version} />
  {:else if page === '/user-script'}
    <UserScript />
  {:else}
    <Search {url} {canAutoSend} />
  {/if}
</main>

<style>
  .app-brand { min-inline-size: 0; }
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
