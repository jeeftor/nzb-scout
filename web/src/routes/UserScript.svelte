<script lang="ts">
  const title = 'User Script';
</script>

<svelte:head>
  <title>{title} · nzb-scout</title>
</svelte:head>

<h1>{title}</h1>

<section aria-labelledby="abook-heading">
  <h2 id="abook-heading">abook.link</h2>
  <p>The planned browser script will read the search string after you thank a post. It can also read the NZB password, title, and author if the post includes them.</p>
  <p>For now, thank the post, then copy its search string into the Header field in nzb-scout. You can also enter the NZB password and title.</p>
  <a class="button-ghost" href="/search">Open Search</a>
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
</style>
