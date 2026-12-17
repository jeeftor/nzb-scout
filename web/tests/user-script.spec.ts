import { readFile } from 'node:fs/promises';
import { expect, test } from '@playwright/test';
import type { Page } from '@playwright/test';

const forum = 'https://abook.link';
const searchLink = 'Search in nzb-scout';
const fixtureOrigin = 'https://scout.example.test';

async function loadForum(page: Page, path: string, body: string) {
  await page.route(`${forum}/**`, (route) => route.fulfill({
    contentType: 'text/html',
    body: `<!doctype html><html lang="en"><head><title>Sample discussion - abook.link</title></head><body>${body}</body></html>`,
  }));
  await page.goto(`${forum}${path}`);
}

async function installFixture(page: Page, origin: string) {
  const [template, logo] = await Promise.all([
    readFile(new URL('../abook.user.js', import.meta.url), 'utf8'),
    readFile(new URL('../../assets/logo.svg', import.meta.url), 'base64'),
  ]);
  await page.addScriptTag({ content: template
    .replace('"__NZB_SCOUT_ORIGIN__"', JSON.stringify(origin))
    .replace('"__NZB_SCOUT_LOGO__"', JSON.stringify(`data:image/svg+xml;base64,${logo}`)),
  });
}

test('userscript waits for manual thanks and starts one search on click', async ({ page, context, baseURL }, testInfo) => {
  if (!baseURL) throw new Error('The local nzb-scout fixture needs a baseURL.');
  const origin = new URL(baseURL).origin;
  const jobId = '01ARZ3NDEKTSV4RRFFQ69G5FAV';
  const sourceUrl = `${forum}/d/101/7`;
  const sourceBoard = 'kids-children-12';
  const job = {
    id: jobId,
    status: 'done',
    query: { header: 'EXAMPLE + & release', title: 'Sample Author - The Example Book', firstHit: true, sourceUrl, sourceBoard },
    createdAt: '2026-01-01T00:00:00Z',
    results: [],
    engines: {},
  };
  const writes: { path: string; body: unknown }[] = [];
  await context.route(`${origin}/api/v1/header-archive/activity`, (route) => route.fulfill({
    json: { enabled: false, running: false },
  }));
  await context.route(`${origin}/version`, (route) => route.fulfill({
    json: { version: '0.5.0-fixture', commit: 'abc123456789', buildDate: '2026-01-01T00:00:00Z' },
  }));
  await context.route(`${origin}/api/v1/**`, async (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    if (request.method() === 'POST') {
      writes.push({ path, body: request.postDataJSON() });
      return route.fulfill({ status: 201, json: job });
    }
    if (path === '/api/v1/history') return route.fulfill({ json: { items: [{ job, sends: [] }, { job: { ...job, id: 'no-source', query: { header: 'Earlier search', title: 'Earlier search', firstHit: true } }, sends: [] }] } });
    if (path === `/api/v1/jobs/${jobId}`) return route.fulfill({ json: job });
    if (path === `/api/v1/jobs/${jobId}/events`) return route.fulfill({
      contentType: 'text/event-stream', body: `event: snapshot\ndata: ${JSON.stringify(job)}\n\n`,
    });
    await route.fulfill({ json: [] });
  });
  await loadForum(page, '/d/101-sample/4?example=ignored#elsewhere', `
    <script id="flarum-json-payload" type="application/json">${JSON.stringify({
      resources: [{ type: 'tags', id: 'unrelated', attributes: { slug: 'other-99', isPrimary: true } }],
      apiDocument: {
        data: { type: 'discussions', id: '101', relationships: { tags: { data: [{ type: 'tags', id: '11' }] } } },
        included: [{ type: 'tags', id: '11', attributes: { slug: sourceBoard, isPrimary: true, isHidden: false } }],
      },
    })}</script>
    <h1 class="DiscussionHero-title">Discussion title</h1>
    <dl class="abook-rail-specs"><dt>Author</dt><dd>Discussion author</dd></dl>
    <div class="PostStream-item" data-number="7"><article class="Post-body">
      <table><tbody><tr><td class="abook-release-info">
        <strong>General Information</strong><br>
        ===================<br>
        Title: <span>The Example Book</span><br>
        Author: <span>Sample Author</span><br>
        Read By: <span>Sample Narrator</span>
      </td></tr></tbody></table>
      <div id="release" class="abook-gate abook-gate-locked"><button type="button">Say thanks</button></div>
    </article></div>
  `);
  await page.evaluate(() => {
    const release = document.querySelector('#release')!;
    release.querySelector('button')!.addEventListener('click', () => {
      release.classList.replace('abook-gate-locked', 'abook-gate-open');
      release.innerHTML = `<div class="abook-gate-lbl">
        <span class="abook-gate-badge abook-gate-badge--open">Unlocked</span>
      </div><div class="abook-gate-body">
        <p><span> Search: </span></p><pre><code>EXAMPLE + &amp; release</code></pre>
        <button class="abook-copy-btn" type="button">Copy string</button>
        <p>Password:</p><pre><code>sample +#&amp;?</code></pre>
        <button class="abook-copy-btn" type="button">Copy string</button>
      </div>`;
    });
  });
  await installFixture(page, origin);

  const link = page.getByRole('link', { name: searchLink, exact: true });
  await expect(link).toHaveCount(0);
  await page.getByRole('button', { name: 'Say thanks' }).click();
  await expect(link).toHaveCount(1);
  const status = page.locator('.abook-gate-lbl');
  await expect(status.getByRole('link', { name: searchLink, exact: true })).toHaveCount(1);
  await expect(status.getByText('Unlocked', { exact: true })).toBeVisible();
  expect(writes).toEqual([]);
  const icon = link.locator('img');
  await expect(icon).toHaveAttribute('alt', '');
  await expect(icon).toHaveJSProperty('complete', true);
  expect(await icon.evaluate((image: HTMLImageElement) => image.naturalWidth)).toBeGreaterThan(0);

  const destination = new URL(await link.getAttribute('href') ?? '');
  expect(destination.origin).toBe(origin);
  expect(destination.pathname).toBe('/search');
  expect(destination.searchParams.get('auto')).toBe('1');
  expect(destination.searchParams.get('source_url')).toBe(sourceUrl);
  expect(destination.searchParams.get('source_board')).toBe(sourceBoard);
  expect(destination.searchParams.has('send')).toBe(false);
  const [scout] = await Promise.all([page.waitForEvent('popup'), link.click()]);
  await expect(scout).toHaveURL(`${origin}/jobs/${jobId}`);
  expect(writes).toEqual([{
    path: '/api/v1/jobs',
    body: { header: 'EXAMPLE + & release', title: 'Sample Author - The Example Book', password: 'sample +#&?', groups: [], sourceUrl, sourceBoard },
  }]);
  await scout.reload();
  await scout.getByRole('button', { name: 'Edit', exact: true }).click();
  await expect(scout).toHaveURL((url) => url.searchParams.get('source_url') === sourceUrl);
  await expect(scout).toHaveURL((url) => url.searchParams.get('source_board') === sourceBoard);

  await scout.getByRole('link', { name: 'History', exact: true }).click();
  const original = scout.getByRole('link', { name: 'Original post · abook.link', exact: true });
  await expect(original).toHaveCount(1);
  await expect(original).toHaveAttribute('href', sourceUrl);
  await expect(original).toHaveAttribute('target', '_blank');
  await expect(original).toHaveAttribute('rel', 'noopener noreferrer');
  await expect(scout.getByRole('link', { name: 'Forum · abook.link', exact: true })).toHaveAttribute('href', `${forum}/t/${sourceBoard}`);
  await scout.screenshot({ path: testInfo.outputPath('history-forum-backlinks.png'), animations: 'disabled' });
  const row = scout.getByRole('row').filter({ has: original });
  await row.getByRole('button', { name: 'Search again', exact: true }).click();
  await expect(scout).toHaveURL(`${origin}/jobs/${jobId}`);
  expect(writes[1]).toEqual({ path: `/api/v1/jobs/${jobId}/repeat`, body: null });
  await scout.getByRole('button', { name: 'Edit', exact: true }).click();
  await expect(scout).toHaveURL((url) => url.searchParams.get('source_url') === sourceUrl && url.searchParams.get('source_board') === sourceBoard);
});

test('userscript selects the current child board after navigating away from the initial discussion', async ({ page }) => {
  await loadForum(page, '/d/101-sample', `
    <script id="flarum-json-payload" type="application/json">{
      "apiDocument": {
        "data": {"type":"discussions","id":"101","relationships":{"tags":{"data":[{"type":"tags","id":"11"}]}}},
        "included":[{"type":"tags","id":"11","attributes":{"slug":"kids-children-12","isPrimary":true}}]
      }
    }</script>
    <div class="abook-gate abook-gate-open"><div class="abook-gate-body"><p>Search: SAMPLE</p></div></div>`);
  await installFixture(page, fixtureOrigin);
  const link = page.getByRole('link', { name: searchLink });
  await expect(link).toHaveAttribute('href', /source_board=kids-children-12/);
  await page.evaluate(() => {
    history.pushState({}, '', '/d/102-next');
    window.dispatchEvent(new PopStateEvent('popstate'));
  });
  await expect(link).not.toHaveAttribute('href', /source_board/);
  await page.evaluate(() => {
    const parent = { data: { id: '20', attributes: { slug: 'non-fiction-20', isPrimary: true } } };
    const child = {
      data: {
        id: '21', attributes: { slug: 'biography-21' },
        relationships: { parent: { data: { type: 'tags', id: '20' } } },
      },
    };
    Object.assign(window, { app: { current: { get: () => ({ id: () => '102', tags: () => [parent, child] }) } } });
    document.querySelector('.abook-gate-body p')!.textContent = 'Search: NEXT SAMPLE';
  });
  await expect(link).toHaveAttribute('href', /source_board=biography-21/);
});

test('the unlocked action fits narrow layouts and adapts to the forum theme', async ({ page }) => {
  await loadForum(page, '/d/104-search-action', `
    <style>.abook-gate { padding: 24px; } .abook-btn { border: 1px solid; padding: 8px 12px; }</style>
    <div class="abook-gate abook-gate-open">
      <div class="abook-gate-lbl"><span class="abook-gate-badge--open">Unlocked</span></div>
      <div class="abook-gate-body"><p>Search: SAMPLE HEADER</p></div>
    </div>`);
  await page.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
  await page.setViewportSize({ width: 640, height: 480 });
  await installFixture(page, fixtureOrigin);
  const label = page.getByText('Unlocked', { exact: true });
  const link = page.getByRole('link', { name: searchLink, exact: true });
  const badge = (await label.boundingBox())!;
  const desktop = (await link.boundingBox())!;
  expect(desktop.x).toBeGreaterThan(badge.x + badge.width);
  expect(Math.abs(desktop.y + desktop.height / 2 - badge.y - badge.height / 2)).toBeLessThan(2);
  await expect(link).toHaveCSS('background-color', 'rgb(244, 193, 90)');
  expect(await link.evaluate((element) => getComputedStyle(element).boxShadow)).not.toBe('none');
  await page.keyboard.press('Tab');
  await expect(link).toBeFocused();
  await expect(link).toHaveCSS('outline-style', 'solid');

  await page.setViewportSize({ width: 260, height: 480 });
  await page.evaluate(() => { document.documentElement.dataset.theme = 'light'; });
  const mobile = (await link.boundingBox())!;
  const narrowBadge = (await label.boundingBox())!;
  expect(mobile.y).toBeGreaterThan(narrowBadge.y + narrowBadge.height);
  expect(mobile.x + mobile.width).toBeLessThan(260);
  await expect(link).toHaveCSS('background-color', 'rgb(255, 237, 189)');
  await expect(link).toHaveCSS('box-shadow', 'none');
});

test('userscript opens plain clicks with window.open so the tab stays script-closable', async ({ page }) => {
  await loadForum(page, '/d/109-window-open', `
    <h1 class="DiscussionHero-title">Window open discussion</h1>
    <article class="PostStream-item" data-number="1"><div class="Post-body">
      <table><tbody><tr><td class="abook-release-info">
        <strong>General Information</strong><br>
        Title: Window Book<br>
        Author: Sample Author
      </td></tr></tbody></table>
      <div class="abook-gate abook-gate-open">
        <div class="abook-gate-lbl"><span class="abook-gate-badge abook-gate-badge--open">Unlocked</span></div>
        <div class="abook-gate-body"><p>Search: WINDOW HEADER</p><p>Password: window-pass</p></div>
      </div>
    </div></article>`);
  await installFixture(page, fixtureOrigin);
  const link = page.getByRole('link', { name: searchLink, exact: true }).first();
  await expect(link).toHaveCount(1);
  await page.evaluate(() => {
    (window as unknown as { openCalls: unknown[][] }).openCalls = [];
    window.open = (...args: unknown[]) => {
      (window as unknown as { openCalls: unknown[][] }).openCalls.push(args);
      return null;
    };
  });
  await link.click();
  const calls = await page.evaluate(() => (window as unknown as { openCalls: unknown[][] }).openCalls);
  expect(calls).toHaveLength(1);
  expect(String(calls[0][0])).toContain(`${fixtureOrigin}/search?`);
  expect(new URL(String(calls[0][0])).searchParams.get('header')).toBe('WINDOW HEADER');
  expect(calls[0][1]).toBe('_blank');
  expect(String(calls[0][2])).toContain('noopener');
  expect(page.url()).toBe(`${forum}/d/109-window-open`);
});

test('userscript reads table-rendered search and password fields', async ({ page }) => {
  await loadForum(page, '/d/107-table-release', `
    <h1 class="DiscussionHero-title">Table discussion</h1>
    <article class="PostStream-item" data-number="1"><div class="Post-body">
      <table><tbody><tr><td class="abook-release-info">
        <strong>General Information</strong><br>
        Title: Table Book<br>
        Author: Sample Author
      </td></tr></tbody></table>
      <div class="abook-gate abook-gate-open">
        <div class="abook-gate-lbl"><span class="abook-gate-badge abook-gate-badge--open">Unlocked</span></div>
        <div class="abook-gate-body">
          <table><tbody>
            <tr><td><br>Search:<br></td><td><br><strong>TABLE SEARCH VALUE</strong><br></td></tr>
            <tr><td><br>Password:<br></td><td><br><strong>table.password</strong><br></td></tr>
          </tbody></table>
        </div>
      </div>
    </div></article>`);
  await installFixture(page, fixtureOrigin);
  const link = page.locator('.abook-gate-lbl').getByRole('link', { name: searchLink, exact: true });
  await expect(link).toHaveCount(1);
  const params = new URL(await link.getAttribute('href') ?? '').searchParams;
  expect(params.get('header')).toBe('TABLE SEARCH VALUE');
  expect(params.get('password')).toBe('table.password');
  expect(params.get('title')).toBe('Sample Author - Table Book');
  expect(params.get('source_url')).toBe(`${forum}/d/107/1`);
});

test('userscript reads General Information per post and fills in missing metadata', async ({ page }) => {
  await loadForum(page, '/d/103-multiple-releases', `
    <h1 class="DiscussionHero-title">Series Discussion</h1>
    <dl class="abook-rail-specs"><dt>Author</dt><dd>Sidebar Author</dd></dl>
    <article class="PostStream-item Post-body" data-number="1">
      <p><strong>General Information</strong><br>Title: First Book</p>
      <p><strong>Description</strong></p>
      <p>Author: A character in the description.</p>
      <div class="abook-gate abook-gate-open"><div class="abook-gate-body"><p>Search: FIRST FIXTURE</p></div></div>
    </article>
    <article class="PostStream-item Post-body" data-number="8">
      <p>General Information<br>AUTHORS: Release Author, Other Author</p>
      <div class="abook-gate abook-gate-open"><div class="abook-gate-body"><p>Search: SECOND FIXTURE</p></div></div>
    </article>`);
  await installFixture(page, fixtureOrigin);
  const links = page.getByRole('link', { name: searchLink, exact: true });
  await expect(links).toHaveCount(2);
  const titles = await links.evaluateAll((elements) =>
    elements.map((element) => new URL((element as HTMLAnchorElement).href).searchParams.get('title')));
  expect(await links.evaluateAll((elements) => elements.map((element) =>
    new URL((element as HTMLAnchorElement).href).searchParams.get('source_url')))).toEqual([
    `${forum}/d/103/1`, `${forum}/d/103/8`,
  ]);
  expect(titles).toEqual(['Sidebar Author - First Book', 'Release Author, Other Author - Series Discussion']);
});

test('userscript handles discussion navigation and optional passwords', async ({ page }) => {
  await loadForum(page, '/all', `
    <div class="abook-gate abook-gate-open"><div class="abook-gate-body">
      <p>Search:</p><pre><code>LISTING EXAMPLE</code></pre>
    </div></div>
  `);
  await installFixture(page, fixtureOrigin);
  const links = page.getByRole('link', { name: searchLink, exact: true });
  await expect(links).toHaveCount(0);

  await page.evaluate(() => {
    history.pushState({}, '', '/d/102-next-example');
    document.title = 'Another Example - abook.link';
    document.body.innerHTML = `
      <article class="Post-body">
        <div class="abook-gate abook-gate-open"><div class="abook-gate-body">
          <p>CoDe :</p><pre><code>CODE WITHOUT PASSWORD</code></pre>
        </div></div>
        <div class="abook-gate abook-gate-open"><div class="abook-gate-body">
          <p>Search:</p><pre><code>CODE WITH PASSWORD</code></pre><p>Password: old.example</p>
        </div></div>
        <div class="abook-gate abook-gate-locked"><div class="abook-gate-body">
          <p>Search:</p><pre><code>LOCKED FIXTURE</code></pre>
        </div></div>
      </article>
    `;
  });
  await expect(links).toHaveCount(2);
  const [first, second] = await links.evaluateAll((elements) =>
    elements.map((element) => new URL((element as HTMLAnchorElement).href).search));
  await expect(page.locator('pre + div').getByRole('link', { name: searchLink, exact: true })).toHaveCount(2);
  const withoutPassword = new URLSearchParams(first);
  const withPassword = new URLSearchParams(second);
  expect(withoutPassword.get('header')).toBe('CODE WITHOUT PASSWORD');
  expect(withoutPassword.get('title')).toBe('Another Example');
  expect(withoutPassword.get('source_url')).toBe(`${forum}/d/102`);
  expect(withoutPassword.has('password')).toBe(false);
  expect(withPassword.get('header')).toBe('CODE WITH PASSWORD');
  expect(withPassword.get('password')).toBe('old.example');

  await page.evaluate(() => {
    document.querySelector('.abook-gate-open')!.classList.replace('abook-gate-open', 'abook-gate-locked');
  });
  await expect(links).toHaveCount(1);
  const remaining = await links.evaluate((link) => new URL((link as HTMLAnchorElement).href).searchParams.get('header'));
  expect(remaining).toBe('CODE WITH PASSWORD');
});

test('a shared unlock block gives each book its own search key, title, and optional password', async ({ page }) => {
  await loadForum(page, '/d/105-series', `
    <h1 class="DiscussionHero-title">Example Series</h1>
    <dl class="abook-rail-specs"><dt>Author</dt><dd>Example Author</dd></dl>
    <article class="PostStream-item" data-number="3"><div class="abook-gate abook-gate-open">
      <div class="abook-gate-lbl"><span class="abook-gate-badge--open">Unlocked</span></div>
      <div class="abook-gate-body">
        <table><tr><td><strong>First Book</strong></td></tr></table>
        <p><strong>Search Key:</strong></p>
        <p>Code:</p><pre><code>HEADER ONE</code></pre>
        <button class="abook-copy-btn">Copy string</button>
        <p>Password:</p><p>Code:</p><pre><code>first-pass</code></pre>
        <table><tr><td><strong>Second Book</strong></td></tr></table>
        <p>Search Key:</p><p>Code:</p><pre><code>HEADER TWO</code></pre>
        <p>Password:</p><p>Code:</p><pre><code>second-pass</code></pre>
        <table><tr><td><strong>Third Book</strong></td></tr></table>
        <p>Search Key:</p><p>Code:</p><pre><code>HEADER THREE</code></pre>
      </div>
    </div></article>
  `);
  await installFixture(page, fixtureOrigin);
  const links = page.getByRole('link', { name: searchLink, exact: true });
  await expect(links).toHaveCount(3);
  await expect(page.locator('.abook-gate-lbl').getByRole('link')).toHaveCount(0);
  await expect(page.locator('.abook-copy-btn + [data-nzb-scout-search]')).toHaveCount(1);
  const searches = await links.evaluateAll((elements) => elements.map((element) =>
    Object.fromEntries(new URL((element as HTMLAnchorElement).href).searchParams)));
  expect(searches).toEqual([
    { header: 'HEADER ONE', title: 'Example Author - First Book', password: 'first-pass', auto: '1', source_url: `${forum}/d/105/3` },
    { header: 'HEADER TWO', title: 'Example Author - Second Book', password: 'second-pass', auto: '1', source_url: `${forum}/d/105/3` },
    { header: 'HEADER THREE', title: 'Example Author - Third Book', auto: '1', source_url: `${forum}/d/105/3` },
  ]);
  await page.locator('.abook-gate').evaluate((gate) => gate.classList.replace('abook-gate-open', 'abook-gate-locked'));
  await expect(links).toHaveCount(0);
  await page.locator('.abook-gate').evaluate((gate) => gate.classList.replace('abook-gate-locked', 'abook-gate-open'));
  await expect(links).toHaveCount(3);
});

test('userscript adds a rail search button only for a thanked single-release post', async ({ page }) => {
  await loadForum(page, '/d/106-rail', `
    <style>.abook-rail-thanked { display: flex; }</style>
    <div class="abook-showcase-layout">
      <aside class="abook-showcase-rail"><div class="abook-rail-actions">
        <div class="abook-rail-thanked">Thanked ✓</div>
        <div class="abook-rail-act-row"><button type="button">Reply</button></div>
      </div></aside>
      <div class="abook-showcase-main"><article class="PostStream-item" data-number="9">
        <div class="Post-body"><div class="abook-gate abook-gate-open">
          <div class="abook-gate-lbl"><span class="abook-gate-badge--open">Unlocked</span></div>
          <div class="abook-gate-body"><p>Search: RAIL HEADER</p><p>Password: rail-pass</p></div>
        </div></div>
      </article></div>
    </div>
    <article class="PostStream-item" data-number="10">
      <div class="Post-body"><div class="abook-gate abook-gate-open">
        <div class="abook-gate-body"><p>Search: FIRST OF TWO</p><p>Search: SECOND OF TWO</p></div>
      </div></div>
      <aside class="abook-showcase-rail"><div class="abook-rail-actions">
        <div class="abook-rail-thanked">Thanked ✓</div>
      </div></aside>
    </article>
    <article class="PostStream-item" data-number="11">
      <div class="Post-body"><div class="abook-gate abook-gate-open">
        <div class="abook-gate-body"><p>Search: UNTHANKED HEADER</p></div>
      </div></div>
      <aside class="abook-showcase-rail"><div class="abook-rail-actions">
        <button type="button" class="abook-btn abook-btn-full">Say thanks to unlock</button>
      </div></aside>
    </article>
  `);
  await installFixture(page, fixtureOrigin);
  const railRows = page.locator('.abook-rail-actions > [data-nzb-scout-search]');
  await expect(railRows).toHaveCount(1);
  const railLink = railRows.getByRole('link', { name: searchLink, exact: true });
  const href = await railLink.getAttribute('href');
  const params = new URL(href ?? '').searchParams;
  expect(params.get('header')).toBe('RAIL HEADER');
  expect(params.get('password')).toBe('rail-pass');
  expect(params.get('source_url')).toBe(`${forum}/d/106/9`);
  await expect(page.locator('.abook-showcase-layout').first().locator('.abook-rail-thanked')).toBeHidden();
  await expect(railRows).toHaveJSProperty('nextElementSibling.className', 'abook-rail-thanked');
  await expect(page.locator('article[data-number="10"] .abook-rail-thanked, .PostStream-item[data-number="10"] .abook-rail-thanked')).toBeVisible();
  await expect(page.getByRole('link', { name: searchLink, exact: true })).toHaveCount(5);
});

test('the rail search button stays in the DOM and survives a slow click', async ({ page }) => {
  await loadForum(page, '/d/108-rail-churn', `
    <style>.abook-rail-thanked { display: flex; }</style>
    <div class="abook-showcase-layout">
      <aside class="abook-showcase-rail"><div class="abook-rail-actions">
        <div class="abook-rail-thanked">Thanked ✓</div>
        <div class="abook-rail-act-row"><button type="button">Reply</button></div>
      </div></aside>
      <div class="abook-showcase-main"><article class="PostStream-item" data-number="9">
        <div class="Post-body"><div class="abook-gate abook-gate-open">
          <div class="abook-gate-lbl"><span class="abook-gate-badge--open">Unlocked</span></div>
          <div class="abook-gate-body"><p>Search: RAIL HEADER</p><p>Password: rail-pass</p></div>
        </div></div>
      </article></div>
    </div>
  `);
  await installFixture(page, fixtureOrigin);
  const railLink = page.locator('.abook-showcase-rail [data-nzb-scout-search] a');
  await expect(railLink).toHaveCount(1);

  const churn = await page.evaluate(async () => {
    const row = document.querySelector('.abook-rail-actions > [data-nzb-scout-search]');
    let moves = 0;
    const observer = new MutationObserver((records) => {
      for (const record of records) {
        for (const node of [...record.removedNodes, ...record.addedNodes]) {
          if (node === row || (node instanceof Element && node.contains(row))) moves++;
        }
      }
    });
    observer.observe(document.body, { childList: true, subtree: true });
    await new Promise((resolve) => setTimeout(resolve, 400));
    observer.disconnect();
    return moves;
  });
  expect(churn).toBe(0);

  await page.evaluate(() => {
    (window as unknown as { railClicks: number }).railClicks = 0;
    document.querySelector('.abook-showcase-rail [data-nzb-scout-search] a')!
      .addEventListener('click', () => { (window as unknown as { railClicks: number }).railClicks++; });
  });
  const box = await railLink.boundingBox();
  if (!box) throw new Error('rail link has no box');
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.down();
  await page.waitForTimeout(200);
  await page.mouse.up();
  await expect.poll(() => page.evaluate(() => (window as unknown as { railClicks: number }).railClicks)).toBe(1);
});


const notFoundBody = `<!doctype html><html lang="en"><head><title>abook.link</title></head><body>
  <div class="container">
    <p>The page you requested could not be found.</p>
    <p><a href="https://abook.link">Return to abook.link</a></p>
  </div>
</body></html>`;

async function routeForumSession(page: Page, state: { guest: boolean }) {
  await page.route(`${forum}/**`, (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === '/') {
      const nav = state.guest
        ? '<nav class="abook-nav abook-nav--guest"></nav><button class="abook-guest-btn">Log in</button>'
        : '<nav class="abook-nav abook-nav--member"></nav>';
      return route.fulfill({
        contentType: 'text/html',
        body: `<!doctype html><html lang="en"><head><title>abook.link</title></head><body>${nav}</body></html>`,
      });
    }
    return route.fulfill({ contentType: 'text/html', body: notFoundBody });
  });
}

test('userscript offers sign-in on the signed-out not-found page and returns after login', async ({ page }) => {
  const state = { guest: true };
  const discussionPath = '/d/106168-sample-discussion';
  await routeForumSession(page, state);
  await page.goto(`${forum}${discussionPath}`);
  await installFixture(page, fixtureOrigin);

  const button = page.getByRole('button', { name: 'Sign in to abook.link', exact: true });
  await expect(button).toBeVisible();
  await expect(page.getByText('signed out', { exact: false })).toBeVisible();

  await Promise.all([
    page.waitForURL(`${forum}/`),
    button.click(),
  ]);
  const saved = await page.evaluate(() => localStorage.getItem('nzb-scout:return-to'));
  expect(JSON.parse(saved ?? '{}').url).toBe(`${forum}${discussionPath}`);

  await installFixture(page, fixtureOrigin);
  state.guest = false;
  await page.waitForURL(`${forum}${discussionPath}`, { timeout: 10000 });
  await expect.poll(() => page.evaluate(() => localStorage.getItem('nzb-scout:return-to'))).toBeNull();
});

test('userscript leaves the not-found page alone for members', async ({ page }) => {
  await routeForumSession(page, { guest: false });
  await page.goto(`${forum}/d/106168-sample-discussion`);
  await installFixture(page, fixtureOrigin);
  await page.waitForTimeout(500);
  await expect(page.getByRole('button', { name: 'Sign in to abook.link' })).toHaveCount(0);
  await expect(page.locator('[data-nzb-scout-signin]')).toHaveCount(0);
});

test('catalogue shows only recent browser sign-in state from the userscript', async ({ page, context, baseURL }) => {
  if (!baseURL) throw new Error('The local nzb-scout fixture needs a baseURL.');
  const origin = new URL(baseURL).origin;
  const key = `abook-session:${origin}`;
  type SessionReport = { state: string; at: number } | null;
  let saved: SessionReport = null;
  let sessionID: number | undefined = 0;
  await context.route(`${forum}/**`, (route) => route.fulfill({
    contentType: 'text/html',
    body: `<!doctype html><script id="flarum-json-payload" type="application/json">${JSON.stringify({
      session: { userId: sessionID, csrfToken: 'fixture-forum-csrf' },
    })}</script><main>Forum</main>`,
  }));
  await page.route(`${origin}/api/**`, (route) => route.fulfill({ json: {} }));
  await page.route(`${origin}/api/v1/abook/status`, (route) => route.fulfill({ json: { configured: true } }));
  await page.route(`${origin}/version`, (route) => route.fulfill({ json: { version: 'dev' } }));
  await page.clock.install();
  await page.goto('/abook');
  await expect(page.getByText('Forum sign-in is unverified.')).toBeVisible();
  const install = page.getByRole('link', { name: 'Install or update the userscript' });
  await expect(install).toBeVisible();
  await page.getByLabel('Title', { exact: true }).fill('Example title');

  // Simulate a userscript manager's storage in each page execution context.
  await page.evaluate(() => {
    let report: unknown = null;
    let listener: (() => void) | undefined;
    Object.assign(window, {
      GM_getValue: () => report,
      GM_addValueChangeListener: (_key: string, next: () => void) => { listener = next; },
      fixtureSession: (next: unknown) => { report = next; listener?.(); },
    });
  });
  await installFixture(page, origin);
  await expect(install).toHaveCount(0);
  const opened = context.waitForEvent('page');
  await page.getByRole('link', { name: 'Check sign-in' }).click();
  const forumPage = await opened;
  await forumPage.waitForURL(`${forum}/?nzb_scout_check=1`);
  await forumPage.exposeFunction('fixtureSaveSession', (storageKey: string, value: SessionReport) => {
    expect(storageKey).toBe(key);
    saved = value;
  });
  await forumPage.addInitScript(() => {
    const fixture = window as unknown as { fixtureSaveSession: (key: string, value: unknown) => void };
    Object.assign(window, { GM_setValue: fixture.fixtureSaveSession });
  });
  await forumPage.reload();
  await installFixture(forumPage, origin);
  await expect.poll(() => saved).toEqual({ state: 'signed-out', at: expect.any(Number) });
  const apply = (report: SessionReport) => page.evaluate((value) => {
    (window as unknown as { fixtureSession: (data: unknown) => void }).fixtureSession(value);
  }, report);
  await apply({ state: 'signed-out', at: await page.evaluate(() => Date.now()) });
  await expect(page.getByText('Sign in to abook.link', { exact: true })).toBeVisible();

  sessionID = 42;
  await forumPage.reload();
  await installFixture(forumPage, origin);
  await expect.poll(() => saved).toEqual({ state: 'signed-in', at: expect.any(Number) });
  await apply({ state: 'signed-in', at: await page.evaluate(() => Date.now()) });
  await expect(page.getByText('Recently signed in to abook.link.')).toBeVisible();
  await expect(page.getByLabel('Title', { exact: true })).toHaveValue('Example title');
  await page.clock.fastForward(10 * 60_000 + 1);
  await expect(page.getByText('Forum sign-in is unverified.')).toBeVisible();

  sessionID = undefined;
  await forumPage.reload();
  await installFixture(forumPage, origin);
  await expect.poll(() => saved).toBeNull();
  await forumPage.close();
});

async function scriptVersion() {
  const source = await readFile(new URL('../abook.user.js', import.meta.url), 'utf8');
  const version = /const USER_SCRIPT_VERSION = '([^']+)'/.exec(source)?.[1];
  if (!version) throw new Error('The userscript is missing its runtime version.');
  return version;
}

test('the userscript metadata and runtime version stay in sync', async () => {
  const source = await readFile(new URL('../abook.user.js', import.meta.url), 'utf8');
  const metadata = /@version\s+(\S+)/.exec(source)?.[1];
  expect(metadata).toBeTruthy();
  expect(await scriptVersion()).toBe(metadata);
});

test('the User Script page reports the installed userscript version', async ({ page, baseURL }, testInfo) => {
  if (!baseURL) throw new Error('The local nzb-scout fixture needs a baseURL.');
  const origin = new URL(baseURL).origin;
  await page.route(`${origin}/version`, (route) => route.fulfill({
    json: { version: 'dev', commit: 'abc123456789', buildDate: '2026-01-01T00:00:00Z' },
  }));
  await page.route(`${origin}/api/**`, (route) => route.fulfill({ json: {} }));
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'userAgent', { value: 'Mozilla/5.0 Gecko/20100101 Firefox/130.0' });
  });
  await page.goto('/user-script');
  const status = page.locator('[data-userscript-status]');
  await expect(status.getByRole('heading', { name: 'Warning' })).toBeVisible();
  await expect(status).toContainText('Userscript not detected in Firefox.');
  await expect(status).toContainText('Need a userscript manager?');
  await expect(page.getByRole('link', { name: 'User Script', exact: true }).getByTitle('Userscript not detected')).toBeVisible();
  await page.screenshot({ path: testInfo.outputPath('userscript-firefox-not-detected.png'), fullPage: true, animations: 'disabled' });
  await expect(status).not.toContainText('Install abook.link script');
  const install = page.getByRole('link', { name: 'Install abook.link script', exact: true });
  await expect(install).toHaveAttribute('href', '/user-script/nzb-scout.user.js');
  await expect(page.getByRole('link', { name: 'Reinstall script', exact: true })).toHaveCount(0);

  await installFixture(page, origin);
  await expect(status).toHaveText(`Installed — userscript v${await scriptVersion()}`);
  await expect(status).toHaveAttribute('data-userscript-state', 'installed');
  await expect(install).toHaveCount(0);
  const reinstall = page.getByRole('link', { name: 'Reinstall script', exact: true });
  await expect(reinstall).toBeVisible();
  await expect(reinstall).toHaveAttribute('href', '/user-script/nzb-scout.user.js');
  await expect(reinstall).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
  await page.screenshot({ path: testInfo.outputPath('userscript-installed.png'), fullPage: true, animations: 'disabled' });

  await status.evaluate((element) => { element.textContent = 'Installed — userscript v1.0.9'; });
  await expect(page.getByRole('heading', { name: 'Userscript update available' })).toBeVisible();
  await expect(page.getByText(`You have v1.0.9. This server offers v${await scriptVersion()}.`)).toBeVisible();
  const update = page.getByRole('link', { name: 'Update script', exact: true });
  await expect(update).toBeVisible();
  await expect(page.getByRole('link', { name: 'User Script', exact: true }).getByTitle('Userscript update available')).toBeVisible();
  await page.screenshot({ path: testInfo.outputPath('userscript-update-available.png'), fullPage: true, animations: 'disabled' });
  await expect(update).toHaveAttribute('href', '/user-script/nzb-scout.user.js');
  await expect(reinstall).toHaveCount(0);

  await status.evaluate((element) => { element.textContent = 'Installed — userscript v99.0.0'; });
  await expect(update).toHaveCount(0);
  await expect(status).toHaveText('Installed — userscript v99.0.0');
});

test('the navigation announces updates across pages and clears after the installed script reports the new version', async ({ page, baseURL }) => {
  if (!baseURL) throw new Error('The local nzb-scout fixture needs a baseURL.');
  const origin = new URL(baseURL).origin;
  await page.route(`${origin}/version`, (route) => route.fulfill({ json: { version: 'dev' } }));
  await page.route(`${origin}/api/**`, (route) => route.fulfill({ json: {} }));
  const tab = page.getByRole('navigation', { name: 'Main navigation' }).getByRole('link', { name: 'User Script', exact: true });
  const update = tab.getByTitle('Userscript update available');

  await page.goto('/');
  await expect(update).toHaveCount(0);
  await tab.click();
  await page.locator('[data-userscript-status]').evaluate((status) => {
    status.setAttribute('data-userscript-state', 'installed');
    status.textContent = 'Installed — userscript v1.0.11';
  });
  await expect(update).toBeVisible();
  await expect(tab).toHaveAccessibleDescription('Userscript update available');

  await page.goto('/history');
  await expect(update).toBeVisible();
  await installFixture(page, origin);
  await expect(update).toHaveCount(0);

  await page.goto('/search');
  await expect(update).toHaveCount(0);
});

test('the User Script page recognizes the page-wide signal without a status element update', async ({ page }) => {
  await page.route('**/version', (route) => route.fulfill({ json: { version: 'dev' } }));
  await page.route('**/api/**', (route) => route.fulfill({ json: {} }));
  const version = await scriptVersion();
  await page.addInitScript((installed) => {
    const reportVersion = () => {
      if (!document.documentElement) return;
      document.documentElement.dataset.nzbScoutUserscriptVersion = installed;
      observer.disconnect();
    };
    const observer = new MutationObserver(reportVersion);
    observer.observe(document, { childList: true });
    reportVersion();
  }, version);
  await page.goto('/user-script');
  await expect(page.getByRole('status').filter({ hasText: 'Installed — userscript' })).toHaveText(`Installed — userscript v${version}`);
  await expect(page.getByRole('link', { name: 'Reinstall script' })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Warning' })).toHaveCount(0);
});

test('the User Script navigation warns only on the setup page and clears on detection', async ({ page }) => {
  await page.route('**/version', (route) => route.fulfill({ json: { version: 'dev' } }));
  await page.route('**/api/**', (route) => route.fulfill({ json: {} }));
  const tab = page.getByRole('navigation', { name: 'Main navigation' }).getByRole('link', { name: 'User Script', exact: true });
  const warning = tab.getByTitle('Userscript not detected');
  await page.goto('/');
  await expect(warning).toHaveCount(0);
  await tab.click();
  await expect(warning).toBeVisible();
  await expect(tab).toHaveAccessibleDescription('Userscript not detected');
  await page.evaluate((installed) => {
    document.documentElement.dataset.nzbScoutUserscriptVersion = installed;
  }, await scriptVersion());
  await expect(warning).toHaveCount(0);
  await expect(page.getByRole('link', { name: 'Reinstall script' })).toBeVisible();
});

test('the User Script warning shows Safari setup guidance', async ({ page }, testInfo) => {
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'userAgent', {
      value: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.3 Safari/605.1.15',
    });
  });
  await page.goto('/user-script');
  const status = page.locator('[data-userscript-status]');
  await expect(status.getByRole('heading', { name: 'Warning' })).toBeVisible();
  await expect(status).toContainText('You’re using Safari.');
  await expect(status.getByRole('link', { name: 'Tampermonkey for Safari' })).toBeVisible();
  await page.screenshot({ path: testInfo.outputPath('userscript-safari-setup.png'), fullPage: true, animations: 'disabled' });
  await expect(page.getByRole('link', { name: 'Install abook.link script' })).toBeVisible();
});

const modalFixture = `
  <h1 class="DiscussionHero-title">Modal discussion</h1>
  <article class="PostStream-item" data-number="1"><div class="Post-body">
    <table><tbody><tr><td class="abook-release-info">
      <strong>General Information</strong><br>
      Title: Modal Book<br>
      Author: Sample Author
    </td></tr></tbody></table>
    <div class="abook-gate abook-gate-open">
      <div class="abook-gate-lbl"><span class="abook-gate-badge abook-gate-badge--open">Unlocked</span></div>
      <div class="abook-gate-body"><p>Search: MODAL HEADER</p><p>Password: modal-pass</p></div>
    </div>
  </div></article>`;

async function stubWindowOpen(page: Page) {
  await page.evaluate(() => {
    (window as unknown as { openCalls: unknown[][] }).openCalls = [];
    window.open = (...args: unknown[]) => {
      (window as unknown as { openCalls: unknown[][] }).openCalls.push(args);
      return null;
    };
  });
}

async function openCalls(page: Page) {
  return page.evaluate(() => (window as unknown as { openCalls: unknown[][] }).openCalls);
}

test('userscript offers a compact modal button beside every search link', async ({ page }) => {
  await loadForum(page, '/d/110-modal-button', modalFixture);
  await installFixture(page, fixtureOrigin);
  const modalButton = page.getByRole('button', { name: 'Search here in a modal' });
  await expect(modalButton).toHaveCount(1);
  await expect(modalButton).toHaveAttribute('title', 'Search here');
  const row = modalButton.locator('..');
  await expect(row.getByRole('link', { name: searchLink, exact: true })).toHaveCount(1);
});

test('modal button opens an embedded overlay and the close control dismisses it', async ({ page }) => {
  await loadForum(page, '/d/111-modal-open', modalFixture);
  await installFixture(page, fixtureOrigin);
  await page.getByRole('button', { name: 'Search here in a modal' }).click();
  const backdrop = page.locator('.nzb-scout-modal-backdrop');
  await expect(backdrop).toHaveCount(1);
  const frame = backdrop.locator('iframe');
  const frameUrl = new URL(await frame.getAttribute('src') ?? '');
  expect(frameUrl.origin).toBe(fixtureOrigin);
  expect(frameUrl.pathname).toBe('/search');
  expect(frameUrl.searchParams.get('embed')).toBe('1');
  expect(frameUrl.searchParams.get('header')).toBe('MODAL HEADER');
  expect(frameUrl.searchParams.get('auto')).toBe('1');
  await expect(backdrop.getByRole('button', { name: '× Close' })).toHaveCount(1);
  // Send the ready signal so the fallback timer does not fire mid-test.
  await page.evaluate((origin) => {
    window.dispatchEvent(new MessageEvent('message', { data: { source: 'nzb-scout', kind: 'ready' }, origin }));
  }, fixtureOrigin);
  await backdrop.getByRole('button', { name: '× Close' }).click();
  await expect(backdrop).toHaveCount(0);
});

test('clicking the modal backdrop dismisses the overlay', async ({ page }) => {
  await loadForum(page, '/d/112-modal-backdrop', modalFixture);
  await installFixture(page, fixtureOrigin);
  await page.getByRole('button', { name: 'Search here in a modal' }).click();
  const backdrop = page.locator('.nzb-scout-modal-backdrop');
  await expect(backdrop).toHaveCount(1);
  await page.evaluate((origin) => {
    window.dispatchEvent(new MessageEvent('message', { data: { source: 'nzb-scout', kind: 'ready' }, origin }));
  }, fixtureOrigin);
  // Click the backdrop itself (top-left corner, outside the dialog).
  await backdrop.click({ position: { x: 4, y: 4 } });
  await expect(backdrop).toHaveCount(0);
});

test('the expand control opens the plain search in a tab and closes the modal', async ({ page }) => {
  await loadForum(page, '/d/113-modal-expand', modalFixture);
  await installFixture(page, fixtureOrigin);
  await stubWindowOpen(page);
  await page.getByRole('button', { name: 'Search here in a modal' }).click();
  const backdrop = page.locator('.nzb-scout-modal-backdrop');
  await expect(backdrop).toHaveCount(1);
  await backdrop.getByRole('button', { name: /Open in tab/ }).click();
  await expect(backdrop).toHaveCount(0);
  const calls = await openCalls(page);
  expect(calls).toHaveLength(1);
  const opened = new URL(String(calls[0][0]));
  expect(opened.origin).toBe(fixtureOrigin);
  expect(opened.searchParams.get('header')).toBe('MODAL HEADER');
  expect(opened.searchParams.has('embed')).toBe(false);
});

test('a close message from the scout origin closes the modal, other origins do not', async ({ page }) => {
  await loadForum(page, '/d/114-modal-message', modalFixture);
  await installFixture(page, fixtureOrigin);
  await page.getByRole('button', { name: 'Search here in a modal' }).click();
  const backdrop = page.locator('.nzb-scout-modal-backdrop');
  await expect(backdrop).toHaveCount(1);
  await page.evaluate((origin) => {
    window.dispatchEvent(new MessageEvent('message', { data: { source: 'nzb-scout', kind: 'close' }, origin: 'https://evil.example.test' }));
    window.dispatchEvent(new MessageEvent('message', { data: { source: 'other', kind: 'close' }, origin }));
    window.dispatchEvent(new MessageEvent('message', { data: { source: 'nzb-scout', kind: 'ready' }, origin }));
  }, fixtureOrigin);
  await expect(backdrop).toHaveCount(1);
  await page.evaluate((origin) => {
    window.dispatchEvent(new MessageEvent('message', { data: { source: 'nzb-scout', kind: 'close' }, origin }));
  }, fixtureOrigin);
  await expect(backdrop).toHaveCount(0);
});

test('a modal that never signals readiness falls back to opening a tab', async ({ page }) => {
  test.setTimeout(20000);
  await loadForum(page, '/d/115-modal-fallback', modalFixture);
  await installFixture(page, fixtureOrigin);
  await stubWindowOpen(page);
  await page.getByRole('button', { name: 'Search here in a modal' }).click();
  const backdrop = page.locator('.nzb-scout-modal-backdrop');
  await expect(backdrop).toHaveCount(1);
  await expect(backdrop).toHaveCount(0, { timeout: 10000 });
  const calls = await openCalls(page);
  expect(calls).toHaveLength(1);
  expect(String(calls[0][0])).toContain(`${fixtureOrigin}/search?`);
});

test('a ready message cancels the tab fallback', async ({ page }) => {
  test.setTimeout(20000);
  await loadForum(page, '/d/116-modal-ready', modalFixture);
  await installFixture(page, fixtureOrigin);
  await stubWindowOpen(page);
  await page.getByRole('button', { name: 'Search here in a modal' }).click();
  const backdrop = page.locator('.nzb-scout-modal-backdrop');
  await expect(backdrop).toHaveCount(1);
  await page.evaluate((origin) => {
    window.dispatchEvent(new MessageEvent('message', { data: { source: 'nzb-scout', kind: 'ready' }, origin }));
  }, fixtureOrigin);
  await page.waitForTimeout(6000);
  await expect(backdrop).toHaveCount(1);
  expect(await openCalls(page)).toEqual([]);
  // Cleanup so the modal does not leak into later assertions.
  await backdrop.getByRole('button', { name: '× Close' }).click();
  await expect(backdrop).toHaveCount(0);
});

test('irrelevant mutations do not trigger rescans but gate changes do', async ({ page }) => {
  await loadForum(page, '/d/117-scan-filtering', modalFixture);
  await installFixture(page, fixtureOrigin);
  await expect(page.getByRole('link', { name: searchLink, exact: true }).first()).toHaveCount(1);
  const scans = () => page.evaluate(() => Number(document.documentElement.dataset.nzbScoutScans ?? 0));
  const baseline = await scans();

  // Timestamp-style text churn outside release gates is irrelevant: both direct
  // text edits and leaf textContent swaps, which are how forum timers update.
  await page.evaluate(() => {
    const stamp = document.createElement('time');
    stamp.textContent = 'just now';
    document.body.append(stamp);
  });
  await expect.poll(scans).toBeGreaterThan(baseline);
  const settled = await scans();
  await page.evaluate(() => {
    const stamp = document.querySelector('time')!;
    stamp.textContent = 'a minute ago';
    stamp.firstChild!.nodeValue = 'two minutes ago';
    const hero = document.querySelector('.DiscussionHero-title')!;
    hero.textContent = `Modal discussion ${Math.random()}`;
  });
  await page.waitForTimeout(300);
  expect(await scans()).toBe(settled);

  // Text edits inside a release gate still rescan.
  await page.evaluate(() => {
    document.querySelector('.abook-gate-body p')!.textContent = 'Search: MODAL HEADER';
  });
  await expect.poll(scans).toBeGreaterThan(settled);
});

test('Escape dismisses the modal', async ({ page }) => {
  await loadForum(page, '/d/118-modal-escape', modalFixture);
  await installFixture(page, fixtureOrigin);
  await page.getByRole('button', { name: 'Search here in a modal' }).click();
  const backdrop = page.locator('.nzb-scout-modal-backdrop');
  await expect(backdrop).toHaveCount(1);
  await page.evaluate((origin) => {
    window.dispatchEvent(new MessageEvent('message', { data: { source: 'nzb-scout', kind: 'ready' }, origin }));
  }, fixtureOrigin);
  await page.keyboard.press('Escape');
  await expect(backdrop).toHaveCount(0);
});

test('expand follows the frame navigation and strips the embed marker', async ({ page }) => {
  await loadForum(page, '/d/119-modal-navigate', modalFixture);
  await installFixture(page, fixtureOrigin);
  await stubWindowOpen(page);
  await page.getByRole('button', { name: 'Search here in a modal' }).click();
  const backdrop = page.locator('.nzb-scout-modal-backdrop');
  await expect(backdrop).toHaveCount(1);
  await page.evaluate((origin) => {
    window.dispatchEvent(new MessageEvent('message', { data: { source: 'nzb-scout', kind: 'ready' }, origin }));
    window.dispatchEvent(new MessageEvent('message', { data: { source: 'nzb-scout', kind: 'navigate', path: '/jobs/01JOB123?embed=1' }, origin }));
  }, fixtureOrigin);
  await backdrop.getByRole('button', { name: /Open in tab/ }).click();
  const calls = await openCalls(page);
  expect(calls).toHaveLength(1);
  const opened = new URL(String(calls[0][0]));
  expect(opened.origin).toBe(fixtureOrigin);
  expect(opened.pathname).toBe('/jobs/01JOB123');
  expect(opened.searchParams.has('embed')).toBe(false);
});

test('expand ignores navigate paths that are not site paths', async ({ page }) => {
  await loadForum(page, '/d/120-modal-navigate-guard', modalFixture);
  await installFixture(page, fixtureOrigin);
  await stubWindowOpen(page);
  await page.getByRole('button', { name: 'Search here in a modal' }).click();
  const backdrop = page.locator('.nzb-scout-modal-backdrop');
  await expect(backdrop).toHaveCount(1);
  await page.evaluate((origin) => {
    window.dispatchEvent(new MessageEvent('message', { data: { source: 'nzb-scout', kind: 'ready' }, origin }));
    window.dispatchEvent(new MessageEvent('message', { data: { source: 'nzb-scout', kind: 'navigate', path: 'javascript:alert(1)' }, origin }));
  }, fixtureOrigin);
  await backdrop.getByRole('button', { name: /Open in tab/ }).click();
  const calls = await openCalls(page);
  expect(calls).toHaveLength(1);
  const opened = new URL(String(calls[0][0]));
  expect(opened.pathname).toBe('/search');
  expect(opened.searchParams.get('header')).toBe('MODAL HEADER');
});
