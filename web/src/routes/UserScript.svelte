<script lang="ts">
  const title = 'User Script';
  const destination = document.querySelector<HTMLMetaElement>('meta[name="nzb-scout-user-script-origin"]')?.content
    || window.location.origin;
</script>

<svelte:head>
  <title>{title} · nzb-scout</title>
</svelte:head>

<h1>{title}</h1>

<section aria-labelledby="abook-heading">
  <h2 id="abook-heading">abook.link</h2>
  <p>Install a userscript manager such as Violentmonkey or Tampermonkey, then install the script for this nzb-scout server.</p>
  <dl>
    <dt>Search destination</dt>
    <dd><code>{destination}</code></dd>
  </dl>
  <a class="button-action" href="/user-script/nzb-scout.user.js">Install abook.link script</a>
  <p>On abook.link, click <strong>Say thanks</strong> on a release, then click <strong>Search in nzb-scout</strong> beside <strong>Unlocked</strong> to start a search in a new tab.</p>
  <a href="/search">Open Search</a>
</section>

<style>
  section {
    margin-block-start: 1rem;
    max-inline-size: 42rem;
    padding: 1rem;
    border: 1px solid var(--line);
    border-radius: var(--panel-radius);
    background: var(--petrol-raised);
    box-shadow: var(--shadow-panel);
  }

  p {
    margin-block: .75rem;
    color: var(--lichen);
  }

  dl { margin-block: .75rem; }
  dt { font-weight: 600; }
  dd { margin-inline-start: 0; overflow-wrap: anywhere; }
</style>
