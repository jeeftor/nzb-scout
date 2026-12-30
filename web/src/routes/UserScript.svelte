<script lang="ts">
  import thankImage from '../../../docs/images/01-thank.webp';
  import unlockedImage from '../../../docs/images/02-unlocked.webp';
  import resultsImage from '../../../docs/images/03-results.webp';
  import sendImage from '../../../docs/images/04-send.webp';
  import { bundledUserscriptVersion, userscriptUpdateAvailable } from '../lib/userscript';

  let { reportedVersion, detectionReady, onInstalledVersion }: {
    reportedVersion?: string;
    detectionReady: boolean;
    onInstalledVersion: (version: string) => void;
  } = $props();
  const title = 'User Script';
  const destination = document.querySelector<HTMLMetaElement>('meta[name="nzb-scout-user-script-origin"]')?.content
    || window.location.origin;

  function browserName(agent: string) {
    if (/Edg(?:e|A|iOS)?\//.test(agent)) return 'Edge';
    if (/Firefox\/|FxiOS\//.test(agent)) return 'Firefox';
    if (/OPR\/|OPiOS\//.test(agent)) return 'Opera';
    if (/Chrome\/|CriOS\//.test(agent)) return 'Chrome';
    if (/Version\/[\d.]+.*Safari\//.test(agent)) return 'Safari';
    return undefined;
  }

  const browser = browserName(navigator.userAgent);
  let installStatus = $state<HTMLElement>();
  let statusVersion = $state<string>();
  const installedVersion = $derived(statusVersion ?? reportedVersion);
  const updateAvailable = $derived(userscriptUpdateAvailable(installedVersion));

  // Older installed scripts report by updating this element's text.
  $effect(() => {
    const status = installStatus;
    if (!status) return;
    const readVersion = () => {
      const reportedVersion = status.dataset.userscriptState === 'installed'
        ? /v(\d+\.\d+\.\d+)$/.exec(status.textContent?.trim() ?? '')?.[1]
        : undefined;
      statusVersion = reportedVersion;
      if (reportedVersion) onInstalledVersion(reportedVersion);
    };
    const observer = new MutationObserver(readVersion);
    observer.observe(status, { attributes: true, attributeFilter: ['data-userscript-state'], childList: true, characterData: true, subtree: true });
    readVersion();
    return () => observer.disconnect();
  });

  type Preview = { trigger: HTMLAnchorElement; positionedAbove: boolean; style: string };
  let preview = $state<Preview>();

  function positionPreview(trigger: HTMLAnchorElement) {
    const { top, bottom, left } = trigger.getBoundingClientRect();
    const { clientWidth, clientHeight } = document.documentElement;
    if (bottom <= 0 || top >= clientHeight) {
      preview = undefined;
      return;
    }

    const margin = 12;
    const width = Math.min(416, clientWidth - 2 * margin);
    const desiredHeight = Math.floor(clientHeight / 2);
    const spaceBelow = clientHeight - bottom - margin;
    const spaceAbove = top - margin;
    const positionedAbove = spaceBelow < desiredHeight && spaceAbove > spaceBelow;
    const edge = positionedAbove ? clientHeight - top : bottom;
    const height = Math.min(desiredHeight, positionedAbove ? spaceAbove : spaceBelow);
    const offset = Math.min(Math.max(left, margin), clientWidth - width - margin);
    preview = {
      trigger,
      positionedAbove,
      style: `--preview-edge: ${edge}px; --preview-left: ${offset}px; --preview-width: ${width}px; --preview-height: ${height}px`,
    };
  }

  function refreshPreview() {
    if (preview) positionPreview(preview.trigger);
  }

  function dismissPreview(event: KeyboardEvent) {
    if (event.key === 'Escape') preview = undefined;
  }
</script>

<svelte:window onkeydown={dismissPreview} onscroll={refreshPreview} onresize={refreshPreview} />

<svelte:head>
  <title>{title} · nzb-scout</title>
</svelte:head>

<h1>{title}</h1>

<div class="script-layout">
  <section class="install-panel" aria-labelledby="abook-heading">
    <h2 id="abook-heading">abook.link</h2>
    {#if updateAvailable}
      <div class="install-status" role="status">
        <h3 class="warning-title">Userscript update available</h3>
        <p>You have v{installedVersion}. This server offers v{bundledUserscriptVersion}.</p>
      </div>
    {:else if reportedVersion && !statusVersion}
      <div class="install-status installed-status" role="status">Installed — userscript v{reportedVersion}</div>
    {/if}
    <div class="install-status" bind:this={installStatus}
      hidden={updateAvailable || (!statusVersion && (!!reportedVersion || !detectionReady))} data-userscript-status data-userscript-state="missing" role="status">
      <h3 class="warning-title"><span aria-hidden="true">!</span> Warning</h3>
      {#if browser === 'Safari'}
        <p><strong>You’re using Safari.</strong> We haven’t verified this userscript setup in Safari.</p>
        <p>Use a browser with a userscript manager, or try
          <a href="https://www.tampermonkey.net/index.php?browser=safari&amp;locale=en" target="_blank" rel="noopener noreferrer">Tampermonkey for Safari</a>.</p>
      {:else}
        <p><strong>Userscript not detected in {browser ?? 'this browser'}.</strong></p>
        <p>Need a userscript manager? Try <a href="https://violentmonkey.github.io/get-it/" target="_blank" rel="noopener noreferrer">Violentmonkey</a>
          or <a href="https://www.tampermonkey.net/" target="_blank" rel="noopener noreferrer">Tampermonkey</a>.</p>
        <p>Already installed? Check that the script is enabled for this site in your manager, then reload this page.</p>
      {/if}
    </div>
    <div class="install-target" class:installed={!!installedVersion && !updateAvailable}>
      <dl>
        <dt>Search destination</dt>
        <dd><code>{destination}</code></dd>
      </dl>
      <a class="button-primary install-link" href="/user-script/nzb-scout.user.js">
        {#if updateAvailable}
          Update script
        {:else}
          <span class="install-label">Install abook.link script</span>
          <span class="reinstall-label">Reinstall script</span>
        {/if}
      </a>
    </div>
    <details>
      <summary>How updates work</summary>
      <p>Your userscript manager checks the original installation address for a newer script version. That server must be reachable. If your server address changes, open <strong>User Script</strong> on the new server and install the script there.</p>
    </details>
  </section>

  <section class="steps-panel" aria-labelledby="script-steps">
    <h2 id="script-steps">Use the script</h2>
    <ol>
      <li>
        On an abook.link release, select <strong>Say thanks</strong> to reveal its search details.
        {@render screenshot(thankImage, 'Say thanks to unlock')}
      </li>
      <li>
        Beside <strong>Unlocked</strong>, select <strong>Search in nzb-scout</strong> to start a search in a new tab.
        {@render screenshot(unlockedImage, 'Search in nzb-scout')}
      </li>
      <li>
        Choose <strong>Send to SABnzbd</strong> (or <strong>Send to NZBGet</strong>) on a search result.
        {@render screenshot(resultsImage, 'Search results')}
      </li>
      <li>
        Review the download details and select <strong>Send to SABnzbd</strong> to queue it.
        {@render screenshot(sendImage, 'Send to SABnzbd drawer')}
      </li>
    </ol>
    <a href="/search">Open Search</a>
  </section>
</div>

{#snippet screenshot(src: string, step: string)}
  <a
    class="step-screenshot"
    href={src}
    target="_blank"
    rel="noopener noreferrer"
    aria-label={'Open screenshot of ' + step}
    onpointerenter={(event) => {
      if (event.pointerType !== 'touch') positionPreview(event.currentTarget);
    }}
    onpointerleave={(event) => {
      if (preview?.trigger === event.currentTarget && !event.currentTarget.matches(':focus-visible')) preview = undefined;
    }}
    onfocus={(event) => {
      if (event.currentTarget.matches(':focus-visible')) positionPreview(event.currentTarget);
    }}
    onblur={(event) => {
      if (preview?.trigger === event.currentTarget && !event.currentTarget.matches(':hover')) preview = undefined;
    }}
  >
    Screenshot
    {#if preview?.trigger.getAttribute('href') === src}
      <img {src} alt="" loading="lazy" class:above={preview.positionedAbove} style={preview.style} />
    {/if}
  </a>
{/snippet}

<style>
  .script-layout {
    display: grid;
    gap: 1rem;
    align-items: start;
    max-inline-size: 68rem;
  }

  section {
    min-inline-size: 0;
    padding: clamp(1rem, 3vw, 1.75rem);
    border: 1px solid var(--line);
    border-radius: var(--panel-radius);
    background: var(--petrol-raised);
    box-shadow: var(--shadow-panel);
  }

  .install-panel {
    border-color: color-mix(in oklch, var(--action) 32%, var(--line));
    background: linear-gradient(145deg, var(--action-wash), var(--petrol-raised) 72%);
  }

  :global(:root[data-theme="light"]) .install-panel {
    border-color: var(--line);
    background: var(--petrol-raised);
  }

  .install-panel h2 { font-size: clamp(1.25rem, 2.6vw, 1.75rem); }
  p, li { color: var(--lichen); }
  strong { color: var(--bone); }

  .install-target {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: .75rem 1rem;
    margin-block: 1.25rem .75rem;
    padding: .875rem;
    border: 1px solid var(--line);
    border-radius: 8px;
    background: var(--petrol-raised);
  }

  dl { flex: 1 1 12rem; min-inline-size: 0; margin: 0; }
  dt { color: var(--lichen); font-size: var(--t-small); font-weight: 650; }
  dd { margin: .2rem 0 0; overflow-wrap: anywhere; }
  .install-target a { flex: none; max-inline-size: 100%; }

  .install-status {
    margin-block-start: 1rem;
    padding: .875rem 1rem;
    border: 1px solid var(--sodium);
    border-inline-start-width: .25rem;
    border-radius: 10px;
    background: var(--sodium-wash);
  }
  .warning-title {
    display: flex;
    align-items: center;
    gap: .5rem;
    margin: 0 0 .5rem;
    color: var(--sodium-text);
    font-size: 1rem;
  }
  .warning-title span {
    display: inline-grid;
    place-items: center;
    inline-size: 1.25rem;
    block-size: 1.25rem;
    border: 1px solid currentColor;
    border-radius: 50%;
  }
  .install-status p { margin: 0; }
  .install-status p + p { margin-block-start: .375rem; }
  .install-status a { color: var(--action); font-weight: 650; }
  .installed-status, .install-status:global([data-userscript-state='installed']) {
    border-color: var(--verdigris);
    background: var(--success-wash);
    color: var(--verdigris);
    font-weight: 700;
  }

  .reinstall-label { display: none; }
  .install-target.installed .install-link {
    border-color: transparent;
    background: transparent;
    color: var(--action);
    text-decoration: underline;
  }
  .install-target.installed .install-label { display: none; }
  .install-target.installed .reinstall-label { display: inline; }

  details { border-block-start: 1px solid var(--line); }
  summary { min-block-size: 2.75rem; align-content: center; font-weight: 650; }
  details p { margin-block-end: 0; }

  ol { margin-block: 1rem; padding-inline-start: 1.5rem; }
  li { padding-inline-start: .25rem; }
  li + li { margin-block-start: .75rem; }
  li::marker { color: var(--action); font-weight: 750; }
  .steps-panel a { color: var(--action); font-weight: 650; }
  .step-screenshot { display: block; width: fit-content; font-size: var(--t-small); }
  .step-screenshot img {
    position: fixed;
    z-index: 5;
    inset-block-start: var(--preview-edge);
    inset-inline-start: var(--preview-left);
    inline-size: var(--preview-width);
    max-block-size: var(--preview-height);
    object-fit: contain;
    border: 1px solid var(--line);
    border-radius: 8px;
    background: var(--petrol-raised);
    box-shadow: var(--shadow-panel);
  }
  .step-screenshot img.above {
    inset-block-start: auto;
    inset-block-end: var(--preview-edge);
  }

  @media (min-width: 56rem) {
    .script-layout { grid-template-columns: minmax(0, 1.6fr) minmax(0, 1fr); }
  }

  @media (max-width: 34rem) {
    .install-target a { inline-size: 100%; }
  }
</style>
