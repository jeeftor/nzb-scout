<script lang="ts">
  import { onMount } from 'svelte';
  import logo from '../../assets/logo.svg';
  import { request } from './lib/api';
  import type { paths } from './lib/schema';
  import Search from './routes/Search.svelte';
  import History from './routes/History.svelte';
  import Settings from './routes/Settings.svelte';

  type Theme = 'light' | 'dark';
  type Version = paths['/version']['get']['responses'][200]['content']['application/json'];
  const url = new URL(window.location.href);
  const page = url.pathname === '/history' ? 'history' : url.pathname === '/settings' ? 'settings' : 'search';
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
      <img src={logo} width="32" height="32" alt="">
      <span class="brand-copy">
        <span>nzb-scout</span>
        {#if version !== undefined}<small class="brand-version">{version?.version ?? 'Version unavailable'}</small>{/if}
      </span>
    </a>
    <nav class="app-nav" aria-label="Main navigation">
      <a href="/search" aria-current={page === 'search' ? 'page' : undefined}>Search</a>
      <a href="/history" aria-current={page === 'history' ? 'page' : undefined}>History</a>
      <a href="/settings" aria-current={page === 'settings' ? 'page' : undefined}>Settings</a>
    </nav>
    <button class="theme-toggle" type="button" onclick={toggleTheme}>
      {theme === 'dark' ? 'Light theme' : 'Dark theme'}
    </button>
  </div>
</header>

<main class="app-main" id="main-content" tabindex="-1">
  {#if page === 'history'}
    <History />
  {:else if page === 'settings'}
    <Settings {version} />
  {:else}
    <Search {url} {canAutoSend} />
  {/if}
</main>

<style>
  .app-brand { min-inline-size: 0; }
  .brand-copy { display: grid; min-inline-size: 0; gap: .1875rem; line-height: 1.1; }
  .brand-version { font-size: .6875rem; font-weight: 600; letter-spacing: normal; white-space: normal; overflow-wrap: anywhere; }
</style>
