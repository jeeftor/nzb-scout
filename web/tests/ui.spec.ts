import AxeBuilder from '@axe-core/playwright';
import { expect, test } from '@playwright/test';
import type { Page } from '@playwright/test';
import type { components } from '../src/lib/schema';

type Job = components['schemas']['Job'];
type SendRecord = components['schemas']['SendRecord'];
type CheckReport = components['schemas']['CheckReport'];

const jobId = '01ARZ3NDEKTSV4RRFFQ69G5FAV';
const resultId = '01ARZ3NDEKTSV4RRFFQ69G5FAW';
const createdAt = '2026-11-18T18:20:00Z';
const fixtureVersion = '0.9.3';
const job: Job = {
  id: jobId,
  status: 'done',
  query: { header: 'EXAMPLE123', title: 'Example Audiobook', firstHit: true },
  engines: { nzbindex: { status: 'found', count: 1, durationMs: 810 }, easynews: { status: 'skipped', count: 0, durationMs: 0 } },
  results: [{
    id: resultId, jobId, engines: ['nzbindex'], subject: 'Example Audiobook EXAMPLE123', poster: 'example', groups: ['alt.binaries.example'],
    postedAt: createdAt, size: 1151705088, files: 28, nzbReady: true,
  }],
  createdAt,
  finishedAt: createdAt,
  hit: { engine: 'nzbindex', resultId },
};
const send: SendRecord = {
  id: '01ARZ3NDEKTSV4RRFFQ69G5FAX', resultId, nzoId: 'SABnzbd_nzo_fixture', category: 'test',
  name: 'Example Audiobook', priority: -2, paused: true, status: 'paused', sentAt: createdAt,
};

async function mockAPI(page: Page, capabilities: components['schemas']['Capabilities'] = { sabConfigured: true, checksAvailable: true }) {
  const sent: Record<string, unknown>[] = [];
  const searches: Record<string, unknown>[] = [];
  const oneShots: URLSearchParams[] = [];
  const changes: Record<string, unknown>[] = [];
  let activeJob = job;
  await page.route(/\/(?:api\/v1\/|version(?:\?|$)|readyz(?:\?|$))/, async (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    switch (path) {
      case '/api/v1/capabilities': return route.fulfill({ json: capabilities });
      case '/api/v1/header-archive/activity': return route.fulfill({ json: { enabled: false, running: false } });
      case '/api/v1/header-archive': return route.fulfill({ json: { state: 'disabled', datasets: [] } });
      case '/api/v1/engines': return route.fulfill({ json: [
        { name: 'nzbindex', enabled: true, order: 1, healthy: true, p50Ms: 810 },
        { name: 'nzbking', enabled: false, order: 2, disabledReason: 'missing NZBKing credentials' },
        { name: 'easynews', enabled: false, order: 3, disabledReason: 'Missing account credentials' },
      ] });
      case '/api/v1/providers': return route.fulfill({ json: [{ name: 'example', host: 'news.example.net', connections: 4 }] });
      case '/api/v1/config': {
        if (request.method() === 'PATCH') changes.push(request.postDataJSON() as Record<string, unknown>);
        const pending = changes.length ? { pending: false } : {};
        return route.fulfill({ json: {
          fields: {
            'server.base_url': { value: 'https://nzb.example.net', source: 'env', editable: false },
            'sabnzbd.url': { value: 'https://sab.example.net', source: 'env', editable: false },
            'sabnzbd.category': { value: 'audio', source: 'file', editable: true },
            'sabnzbd.api_key': { set: true, source: 'env-file', editable: false, envFileVar: 'NZBSCOUT_SABNZBD_API_KEY_FILE' },
            'sabnzbd.priority': { value: -100, source: 'file', editable: true },
            'sabnzbd.visible_categories': { value: [], source: 'default', editable: true },
            'sabnzbd.abook_category_mappings': { value: [], source: 'default', editable: true },
            'search.first_hit': { value: true, ...pending, source: 'file', editable: true },
            'engines.binsearch.enabled': { value: true, source: 'file', editable: true },
            'engines.binsearch.connections': { value: 0, source: 'default', editable: true },
            'engines.nzbking.enabled': { value: false, source: 'default', editable: true },
            'nzbking.username': { set: false, source: 'default', editable: true },
            'nzbking.password': { set: false, source: 'default', editable: true },
            'engines.directsearch.hours_back': { value: 12, source: 'default', editable: true },
            'engines.directsearch.hours_forward': { value: 12, source: 'default', editable: true },
            header_archive_dir: { value: '/header-archive', source: 'env', editable: false, envVar: 'NZBSCOUT_HEADER_ARCHIVE_DIR' },
            'engines.directsearch.provider': { value: 'primary', source: 'file', editable: true },
            'engines.directsearch.groups': { value: ['alt.binaries.mp3.abooks'], source: 'default', editable: true },
            header_archive_schedule: { value: 'off', source: 'default', editable: true },
            header_archive_schedule_time: { value: '00:00', source: 'default', editable: true },
            header_archive_schedule_timezone: { value: 'UTC', source: 'default', editable: true },
            header_archive_schedule_weekday: { value: 'sunday', source: 'default', editable: true },
            header_index_auto_import: { value: true, source: 'default', editable: true },
            'engines.directsearch.step': { value: 20000, source: 'default', editable: true },
            'log.level': { value: 'info', source: 'default', editable: true },
          },
          restartRequired: changes.length > 0,
        } });
      }
      case '/api/v1/history': return route.fulfill({ json: { items: [{ job, sends: [send] }] } });
      case '/api/v1/search':
        oneShots.push(new URL(request.url()).searchParams);
        return route.fulfill({ status: 202, json: { job } });
      case '/api/v1/jobs': {
        const input = request.postDataJSON() as Job['query'];
        searches.push(input);
        activeJob = input.sourceBoard ? {
          ...job, query: { ...job.query, sourceUrl: input.sourceUrl, sourceBoard: input.sourceBoard },
        } : job;
        return route.fulfill({ status: 201, headers: { Location: `/api/v1/jobs/${jobId}` }, json: activeJob });
      }
      case `/api/v1/jobs/${jobId}`: return route.fulfill({ json: activeJob });
      case `/api/v1/jobs/${jobId}/sends`: return route.fulfill({ json: [send] });
      case `/api/v1/jobs/${jobId}/events`: return route.fulfill({
        contentType: 'text/event-stream', body: `event: snapshot\ndata: ${JSON.stringify(activeJob)}\n\n`,
      });
      case `/api/v1/results/${resultId}/send`:
        sent.push(request.postDataJSON() as Record<string, unknown>);
        return route.fulfill({ json: send });
      case '/api/v1/sab/categories': return route.fulfill({ json: ['*', 'test', 'audio'] });
      case `/api/v1/sab/status/${send.nzoId}`: return route.fulfill({ json: { status: 'paused', percent: 0, eta: '', sizeLeft: '1.1 GB' } });
      case '/readyz': return route.fulfill({ json: { status: 'ready' } });
      case '/version': return route.fulfill({ json: { version: fixtureVersion, commit: 'abc123456789', buildDate: createdAt } });
      default: return route.fulfill({ status: 404, json: { error: { message: 'No browser fixture for this endpoint.' } } });
    }
  });
  return { sent, searches, oneShots, changes };
}

test('the first-visit guide keeps Search usable and can be reopened from Settings', async ({ page }, testInfo) => {
  const { searches, changes } = await mockAPI(page, { sabConfigured: false, checksAvailable: false });
  await page.route('**/api/v1/engines', (route) => route.fulfill({ json: [
    { name: 'nzbindex', enabled: true, order: 1 },
    { name: 'binsearch', enabled: true, order: 2, healthy: false },
    { name: 'easynews', enabled: false, order: 3 },
  ] }));
  await page.route(`**/api/v1/results/${resultId}/nzb`, (route) => route.fulfill({
    contentType: 'application/x-nzb',
    headers: { 'Content-Disposition': 'attachment; filename="fixture.nzb"' },
    body: '<?xml version="1.0"?><nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"></nzb>',
  }));
  await page.setViewportSize({ width: 320, height: 844 });
  await page.emulateMedia({ colorScheme: 'dark' });
  const guide = page.getByRole('region', { name: 'Get started' });
  const header = page.getByRole('textbox', { name: 'Header', exact: true });

  await page.goto('/search?h=EXAMPLE123&auto=0');
  await expect(guide).toHaveCount(0);
  await expect(header).toHaveValue('EXAMPLE123');
  await page.goto('/');
  await expect(guide.getByText('Public search engines')).toBeVisible();
  await expect(guide.getByText('NZBIndex, BinSearch')).toBeVisible();
  await expect(guide.getByRole('link', { name: 'Add a connection' })).toHaveAttribute('href', '/getting-started');
  const checklist = page.getByRole('region', { name: 'Optional setup' });
  await expect(checklist).toHaveCount(0);
  await expect(header).toBeEditable();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  await checkAccessibility(page);
  await page.screenshot({ path: testInfo.outputPath('first-visit-search-guide-phone-dark.png'), fullPage: true, animations: 'disabled' });
  await guide.getByRole('button', { name: 'Start searching' }).press('Enter');
  await expect(guide).toHaveCount(0);
  await expect(header).toBeFocused();
  await page.reload();
  await expect(guide).toHaveCount(0);
  await expect(page.getByRole('link', { name: 'Set up optional connections' })).toHaveAttribute('href', '/getting-started');

  await page.goto('/search?getting-started=1');
  await expect(guide).toBeVisible();
  await expect(checklist).toBeVisible();
  await guide.getByRole('button', { name: 'Start searching', exact: true }).click();
  await expect(page).toHaveURL(/\/search$/);
  await page.goto('/settings');
  await page.getByRole('link', { name: 'Getting started', exact: true }).click();
  await expect(page).toHaveURL(/\/getting-started$/);
  await expect(guide).toBeVisible();
  await page.getByRole('button', { name: 'Light theme', exact: true }).click();
  await expect(guide).toBeVisible();
  await expect(checklist.getByRole('heading', { name: 'Configured' })).toBeVisible();
  await checkAccessibility(page);
  await page.setViewportSize({ width: 320, height: 1500 });
  await checklist.screenshot({ path: testInfo.outputPath('optional-setup-checklist-phone-light.png'), animations: 'disabled' });
  await page.setViewportSize({ width: 320, height: 844 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  await guide.getByRole('button', { name: 'Start searching', exact: true }).press('Enter');
  await expect(guide).toHaveCount(0);
  await expect(page).toHaveURL(/\/search$/);
  await header.fill('EXAMPLE123');
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  const download = page.waitForEvent('download');
  await page.getByRole('button', { name: 'Download NZB', exact: true }).click();
  expect((await download).suggestedFilename()).toBe('fixture.nzb');
  expect(searches).toHaveLength(1);
  expect(changes).toEqual([]);
});

test('Getting started keeps setup optional and focuses the chosen connection on a phone', async ({ page }) => {
  await mockAPI(page, { sabConfigured: false, checksAvailable: false });
  const fields = {
    'sabnzbd.url': { value: '', source: 'default', editable: true },
    'sabnzbd.api_key': { set: false, source: 'default', editable: true },
    'easynews.username': { set: false, source: 'default', editable: true },
    'easynews.password': { set: false, source: 'default', editable: true },
    'nzbking.username': { set: false, source: 'default', editable: true },
    'nzbking.password': { set: false, source: 'default', editable: true },
  };
  await page.route('**/api/v1/config', (route) => route.fulfill({ json: { fields, setupEnabled: true, restartRequired: false } }));
  const setupRequests: string[] = [];
  await page.route('**/api/v1/setup', (route) => {
    setupRequests.push(route.request().method());
    return route.fulfill({ json: { fields, setupEnabled: true, restartRequired: false } });
  });
  let providerReads = 0;
  let archiveReads = 0;
  await page.route('**/api/v1/providers', (route) => {
    providerReads++;
    return route.fulfill({ json: [] });
  });
  await page.route('**/api/v1/header-archive', (route) => {
    archiveReads++;
    return route.fallback();
  });
  await page.setViewportSize({ width: 320, height: 568 });
  await page.goto('/');
  await expect(page.getByRole('textbox', { name: 'Header', exact: true })).toBeEditable();
  expect(providerReads).toBe(0);
  expect(archiveReads).toBe(0);
  await page.getByRole('link', { name: 'Add a connection', exact: true }).click();
  await expect(page).toHaveURL(/\/getting-started$/);
  const checklist = page.getByRole('region', { name: 'Optional setup' });
  const task = (name: string) => checklist.getByRole('listitem').filter({ has: page.getByRole('heading', { name, exact: true }) });
  await expect(task('Archive headers').getByRole('link', { name: 'Read archive setup guide' })).toHaveAttribute('href', /#archive-headers$/);
  expect(providerReads).toBe(1);
  expect(archiveReads).toBe(1);
  expect(setupRequests).toEqual([]);

  for (const [name, suffix, label] of [
    ['Send to SABnzbd', 'sabnzbd-setup', 'SABnzbd URL'],
    ['Search Easynews', 'easynews-setup', 'Easynews username'],
    ['Search NZBKing', 'nzbking-setup', 'NZBKing username'],
    ['Connect a Usenet provider', 'nntp-setup', 'Provider'],
  ]) {
    await expect(task(name).getByText('Setup key required')).toBeVisible();
    await task(name).getByRole('link', { name: 'Open connection setup' }).click();
    await expect(page).toHaveURL(new RegExp(`section=connections#${suffix}$`));
    const key = page.getByLabel('Setup key', { exact: true });
    await expect(key).toBeFocused();
    await expect(key).toBeInViewport();
    await key.fill('fixture-setup-key');
    await page.getByRole('button', { name: 'Unlock setup' }).click();
    await expect(page.getByLabel(label, { exact: true })).toBeFocused();
    await page.getByRole('link', { name: 'Getting started' }).click();
  }
  expect(setupRequests).toEqual(['GET', 'GET', 'GET', 'GET']);
});

test('Getting started reports service-specific changes and summarizes configured services', async ({ page }) => {
  await mockAPI(page);
  await page.route('**/api/v1/config', (route) => route.fulfill({ json: { restartRequired: true, fields: {
    'sabnzbd.url': { value: 'https://sab.example.net', pending: 'https://new-sab.example.net', source: 'file', editable: false },
    'easynews.username': { set: true, source: 'env-file', editable: false },
    'easynews.password': { set: true, source: 'env-file', editable: false },
  } } }));
  await page.route('**/api/v1/engines', (route) => route.fulfill({ json: [{ name: 'easynews', enabled: true, order: 1 }] }));
  await page.route('**/api/v1/header-archive', (route) => route.fulfill({ json: { state: 'unavailable', datasets: [] } }));
  await page.goto('/getting-started');
  const checklist = page.getByRole('region', { name: 'Optional setup' });
  await expect(checklist.getByText('Restart required', { exact: true })).toHaveCount(1);
  await expect(checklist.getByText('Saved SABnzbd changes take effect after restart.')).toBeVisible();
  await expect(checklist.getByRole('heading', { name: 'Configured' })).toBeVisible();
  await expect(checklist.getByRole('link', { name: 'Open provider tests' })).toBeVisible();
  await expect(checklist.getByRole('link', { name: 'Open Headers status' })).toBeVisible();
  await checklist.getByRole('link', { name: 'Open Easynews test' }).click();
  await expect(page.getByRole('button', { name: 'Test Easynews', exact: true })).toBeVisible();
  await expect(page.locator('#settings-engine-easynews')).toBeFocused();
});

test('Getting started reports deployment ownership and unknown status without guessing from a restart flag', async ({ page }) => {
  await mockAPI(page, { sabConfigured: false, checksAvailable: false });
  await page.route('**/api/v1/config', (route) => route.fulfill({ json: {
    restartRequired: true, setupEnabled: true, readOnly: true, fields: {
      'sabnzbd.api_key': { set: false, source: 'env-file', editable: false, envVar: 'NZBSCOUT_SABNZBD_API_KEY' },
    },
  } }));
  await page.route('**/api/v1/providers', (route) => route.fulfill({ status: 503, json: {} }));
  await page.goto('/getting-started');
  const checklist = page.getByRole('region', { name: 'Optional setup' });
  await expect(checklist.getByText('Some saved settings await restart.', { exact: false })).toBeVisible();
  await expect(checklist.getByText('Restart required', { exact: true })).toHaveCount(0);
  await expect(checklist.getByText('Status unavailable', { exact: true })).toBeVisible();
  await expect(checklist.getByText('The configuration file is read-only.', { exact: false })).toHaveCount(3);
  await expect(checklist.getByText('NZBSCOUT_SABNZBD_API_KEY', { exact: true })).toBeVisible();
  await expect(page.getByRole('textbox', { name: 'Header', exact: true })).toBeEditable();
});

test('Getting started explains hidden credential changes alongside a known pending change', async ({ page }) => {
  await mockAPI(page, { sabConfigured: false, checksAvailable: false });
  await page.route('**/api/v1/config', (route) => route.fulfill({ json: {
    restartRequired: true, setupEnabled: true, fields: {
      'sabnzbd.url': { value: '', pending: 'https://sab.example.net', source: 'file', editable: false },
      'easynews.username': { set: false, source: 'file', editable: false },
      'easynews.password': { set: false, source: 'file', editable: false },
    },
  } }));
  await page.goto('/getting-started');
  const checklist = page.getByRole('region', { name: 'Optional setup' });
  await expect(checklist.getByText('Saved SABnzbd changes take effect after restart.')).toBeVisible();
  const easynews = checklist.getByRole('listitem').filter({ has: page.getByRole('heading', { name: 'Search Easynews' }) });
  await expect(easynews.getByText('Setup key required')).toBeVisible();
  await expect(checklist.getByText(/Saved credential changes may also be waiting for restart/)).toBeVisible();
});

test('Settings configuration retry restores focus to the linked setup control', async ({ page }) => {
  await mockAPI(page);
  let configReads = 0;
  await page.route('**/api/v1/config', (route) => {
    if (++configReads === 1) return route.fulfill({ status: 503, json: {} });
    return route.fulfill({ json: { fields: {}, setupEnabled: true, restartRequired: false } });
  });
  await page.setViewportSize({ width: 320, height: 568 });
  await page.goto('/settings?section=connections#easynews-setup');
  const key = page.getByLabel('Setup key', { exact: true });
  await expect(key).toHaveCount(0);
  await page.getByRole('button', { name: 'Try again', exact: true }).click();
  await expect(key).toBeFocused();
  expect(configReads).toBe(2);
});

test('Getting started requires a provider and group before marking a mounted archive configured', async ({ page }) => {
  await mockAPI(page);
  let groups: string[] = [];
  await page.route('**/api/v1/config', (route) => route.fulfill({ json: { restartRequired: false, fields: {
    'engines.directsearch.provider': { value: 'Example', source: 'file', editable: true },
    'engines.directsearch.groups': { value: groups, source: 'file', editable: true },
  } } }));
  await page.route('**/api/v1/header-archive', (route) => route.fulfill({ json: { state: 'ready', datasets: [] } }));
  await page.goto('/getting-started');
  const checklist = page.getByRole('region', { name: 'Optional setup' });
  await expect(checklist.getByRole('link', { name: 'Open Direct search settings' }))
    .toHaveAttribute('href', '/settings?section=directsearch#setting-engines.directsearch.groups');
  groups = ['alt.binaries.mp3.abooks'];
  await page.reload();
  await expect(checklist.getByRole('link', { name: 'Open Headers', exact: true })).toHaveAttribute('href', '/headers');
  await expect(checklist.getByRole('link', { name: 'Open Direct search settings' })).toHaveCount(0);
});

test('the first-visit guide can be dismissed for the current page without browser storage', async ({ page }) => {
  await mockAPI(page);
  await page.addInitScript(() => {
    const getItem = Storage.prototype.getItem;
    const setItem = Storage.prototype.setItem;
    Storage.prototype.getItem = function (key) {
      if (key === 'nzb-scout.getting-started.dismissed') throw new DOMException('Storage is unavailable', 'SecurityError');
      return getItem.call(this, key);
    };
    Storage.prototype.setItem = function (key, value) {
      if (key === 'nzb-scout.getting-started.dismissed') throw new DOMException('Storage is unavailable', 'SecurityError');
      setItem.call(this, key, value);
    };
  });
  await page.goto('/');
  const guide = page.getByRole('region', { name: 'Get started' });
  await guide.getByRole('button', { name: 'Start searching', exact: true }).click();
  await expect(guide).toHaveCount(0);
  await expect(page.getByRole('textbox', { name: 'Header', exact: true })).toBeFocused();
});

async function themeColor(page: Page, token: string) {
  return page.evaluate((name) => {
    const sample = document.createElement('span');
    sample.style.color = `var(${name})`;
    document.body.append(sample);
    const color = getComputedStyle(sample).color;
    sample.remove();
    return color;
  }, token);
}

async function checkAccessibility(page: Page) {
  const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze();
  expect(violations).toEqual([]);
}

for (const size of [{ name: 'desktop', width: 1440, height: 960 }, { name: 'phone', width: 320, height: 844 }]) {
  for (const colorScheme of ['dark', 'light'] as const) {
    test.describe(`${size.name} ${colorScheme}`, () => {
      test.use({ viewport: { width: size.width, height: size.height }, colorScheme });

      test('navigation and accessibility across the job flow', async ({ page }, testInfo) => {
        await mockAPI(page);
        const navigation = page.getByRole('navigation', { name: 'Main navigation' });
        const buildVersion = page.getByText(`Version ${fixtureVersion}`, { exact: true });
        const headerVersion = page.getByRole('banner').getByText(`Version ${fixtureVersion}`, { exact: true });
        for (const screen of ['Search', 'History', 'Headers', 'Settings', 'User Script']) {
          if (screen === 'Search') {
            await page.goto('/search');
            await expect(page.getByLabel('Header', { exact: true })).toBeVisible();
            await expect(page.getByLabel('Header', { exact: true })).toHaveAccessibleDescription(/NZBLNK link/);
            await expect(page.getByRole('link', { name: /Install abook.link userscript/ })).toHaveAttribute('href', '/user-script');
            await expect(headerVersion).toBeVisible();
            expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(size.width);
            await page.screenshot({ path: testInfo.outputPath('search-form.png'), fullPage: true, animations: 'disabled' });
            await checkAccessibility(page);
            await page.goto(`/jobs/${jobId}`);
            await expect(page.getByText('Example Audiobook EXAMPLE123', { exact: true })).toBeVisible();
            await expect(page.getByRole('heading', { name: 'Example Audiobook', level: 1 })).toBeVisible();
            await expect(page.getByRole('button', { name: /NZBIndex.*found/i })).toBeHidden();
            const results = page.getByRole('region', { name: 'Search results' });
            await expect(results.getByRole('button', { name: 'Download NZB', exact: true })).toBeVisible();
            await expect(results.getByRole('button', { name: 'Check availability', exact: true })).toBeVisible();
          } else {
            await navigation.getByRole('link', { name: screen }).click();
            await expect(page.getByRole('heading', { name: screen, exact: true })).toBeVisible();
            if (screen === 'History') {
              const history = page.getByRole('table', { name: 'Search history' });
              await expect(history.getByRole('link', { name: 'Example Audiobook', exact: true })).toHaveAttribute('href', `/jobs/${jobId}`);
              await expect(history.getByText('EXAMPLE123', { exact: true })).toBeVisible();
            }
            if (screen === 'Headers') {
              const envVar = page.getByText('NZBSCOUT_HEADER_ARCHIVE_DIR', { exact: true });
              const tab = navigation.getByRole('link', { name: 'Headers', exact: true });
              await expect(envVar).toHaveClass(/\benv-var\b/);
              await expect(envVar).toHaveCSS('color', await tab.evaluate((element) => getComputedStyle(element).color));
            }
            if (screen === 'Settings') {
              const buildInfo = page.locator('footer');
              await expect(buildInfo.getByText('abc123456789', { exact: true })).toBeVisible();
              await expect(buildInfo.locator('time')).toHaveAttribute('datetime', createdAt);
              const setup = page.getByRole('region', { name: 'Connection setup', exact: true });
              await expect(setup.getByText('Setup key required', { exact: true })).toBeVisible();
              const instructions = setup.getByText('Configure a setup key', { exact: true });
              const deploymentKey = setup.getByText('NZBSCOUT_SERVER_SETUP_KEY_FILE', { exact: true });
              await expect(deploymentKey).toBeHidden();
              await instructions.press('Enter');
              await expect(deploymentKey).toBeVisible();
              await expect(deploymentKey).toHaveClass(/\benv-var\b/);
              await instructions.press('Enter');
              await expect(deploymentKey).toBeHidden();
              await page.getByRole('button', { name: 'Downloads', exact: true }).click();
              const config = page.getByRole('region', { name: 'Downloads', exact: true });
              await expect(config.getByText('API key', { exact: true })).toBeVisible();
              await expect(config.getByText('Environment file', { exact: true })).toBeVisible();
              await expect(config.locator('[id="config-sabnzbd.category-source"]').getByText('Config file', { exact: true })).toBeVisible();
              await expect(config.getByText('Set', { exact: true })).toBeVisible();
              await expect(config.getByText('NZBSCOUT_SABNZBD_API_KEY_FILE', { exact: true })).toBeVisible();
              const categoryHelp = config.getByRole('button', { name: 'About Category' });
              const priorityHelp = config.getByRole('button', { name: 'About Priority' });
              await categoryHelp.press('Enter');
              await priorityHelp.click();
              await expect(categoryHelp).toHaveAttribute('aria-expanded', 'true');
              await expect(priorityHelp).toHaveAttribute('aria-expanded', 'true');
              await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
              await expect.poll(() => page.evaluate(() => window.scrollY)).toBeGreaterThan(0);
              await expect.poll(async () => (await page.getByRole('banner').boundingBox())?.y).toBe(0);
              await checkAccessibility(page);
              await page.screenshot({ path: testInfo.outputPath('configuration-status.png'), animations: 'disabled' });
              await categoryHelp.press('Enter');
              await expect(categoryHelp).toHaveAttribute('aria-expanded', 'false');
              await expect(priorityHelp).toHaveAttribute('aria-expanded', 'true');
              await page.getByRole('button', { name: 'Edit connection in Connections' }).click();
              await expect(setup).toBeVisible();
              await page.evaluate(() => window.scrollTo(0, 0));
            }
          }
          await expect(headerVersion).toBeVisible();
          await expect(buildVersion).toHaveCount(1);
          await expect(navigation.getByRole('link', { name: screen })).toHaveAttribute('aria-current', 'page');
          await expect(page.locator('html')).toHaveAttribute('data-theme', colorScheme);
          expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(size.width);
          await page.screenshot({ path: testInfo.outputPath(`${screen.toLowerCase()}.png`), fullPage: true, animations: 'disabled' });
          await checkAccessibility(page);
          if (screen === 'User Script') {
            await page.reload();
            await expect(page.getByRole('heading', { name: 'abook.link', exact: true })).toBeVisible();
            const install = page.getByRole('link', { name: 'Install abook.link script' });
            await expect(install).toHaveAttribute('href', '/user-script/nzb-scout.user.js');
            await expect(install).toHaveCSS('background-color', await themeColor(page, '--action'));
            await expect(page.locator('[data-userscript-state="missing"]')).toHaveCSS(
              'background-color', colorScheme === 'light' ? 'rgb(255, 244, 206)' : 'rgb(53, 43, 28)',
            );
            await expect(page.locator('dd')).toHaveText(new URL(page.url()).origin);
            const updateDetails = page.getByText('How updates work', { exact: true });
            const updateInstructions = page.getByText(/Your userscript manager checks/);
            await expect(updateInstructions).toBeHidden();
            await updateDetails.press('Enter');
            await expect(updateInstructions).toBeVisible();
            await page.getByRole('link', { name: 'Open Search', exact: true }).press('Enter');
            await expect(page.getByLabel('Header', { exact: true })).toBeVisible();
          }
          if (screen === 'Search') {
            const send = page.getByRole('button', { name: 'Send to SABnzbd', exact: true }).first();
            await send.click();
            const dialog = page.getByRole('dialog', { name: 'Send to SABnzbd' });
            await expect(dialog).toBeVisible();
            await page.screenshot({ path: testInfo.outputPath('send-drawer.png'), animations: 'disabled' });
            await checkAccessibility(page);
            await page.keyboard.press('Escape');
            await expect(send).toBeFocused();
          }
        }
      });

      test('the development build shows its short commit in the app bar', async ({ page }) => {
        await page.route('**/version', (route) => route.fulfill({
          json: { version: 'dev', commit: 'abc123456789abcd', buildDate: createdAt },
        }));
        await page.goto('/user-script');
        await expect(page.getByRole('banner').getByText('Dev build abc123456789', { exact: true })).toBeVisible();
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(size.width);
      });
    });
  }
}

for (const colorScheme of ['dark', 'light'] as const) {
  test(`Search shows each result source before and after a merge in ${colorScheme} theme`, async ({ page }, testInfo) => {
    await page.emulateMedia({ colorScheme });
    await page.setViewportSize({ width: 320, height: 844 });
    await mockAPI(page);
    const duplicate = { ...job.results[0], id: resultId + '2', engines: ['easynews'], subject: 'Duplicate EXAMPLE123' };
    const canonical = { ...job.results[0], engines: ['nzbindex', 'easynews'] };
    const initial = { ...job, results: [job.results[0], duplicate] };
    let merged = false;
    let loadedInitial = false;
    await page.route(`**/api/v1/jobs/${jobId}`, (route) => {
      // Require the results event to update the row even if the refresh fails.
      if (loadedInitial) return route.fulfill({ status: 404 });
      loadedInitial = true;
      return route.fulfill({ json: initial });
    });
    await page.route(`**/api/v1/jobs/${jobId}/events`, (route) => route.fulfill({
      contentType: 'text/event-stream',
      body: 'retry: 100\n' + (merged
        ? `event: results\ndata: ${JSON.stringify({ results: [canonical] })}\n\n`
        : `event: snapshot\ndata: ${JSON.stringify(initial)}\n\n`),
    }));
    await page.route(`**/api/v1/results/${resultId}/check`, (route) => {
      if (route.request().method() === 'POST') {
        merged = true;
        return route.fulfill({ status: 202, json: { checkId: 'merged-check' } });
      }
      return route.fulfill({ status: 404 });
    });
    await page.goto(`/jobs/${jobId}`);
    const results = page.getByRole('region', { name: 'Search results' });
    const row = (subject: string) => results.locator('tbody tr').filter({
      has: page.getByRole('button', { name: subject, exact: true }),
    });
    const first = row('Example Audiobook EXAMPLE123');
    const second = row('Duplicate EXAMPLE123');
    const sources = (resultRow: ReturnType<typeof row>) => resultRow.getByRole('list', {
      name: 'Engines that found this result',
    }).getByRole('listitem');
    await expect(sources(first)).toHaveText(['NZBIndex']);
    await expect(sources(second)).toHaveText(['Easynews']);
    await expect(first.getByText('Combined using matching message IDs')).toHaveCount(0);
    await first.getByRole('button', { name: 'Check availability', exact: true }).click();
    await expect(sources(first)).toHaveText(['NZBIndex', 'Easynews']);
    await expect(second).toHaveCount(0);
    await expect(first.getByText('Combined using matching message IDs')).toBeVisible();
    const colors = await sources(first).evaluateAll((items) => items.map((item) => getComputedStyle(item).color));
    expect(new Set(colors).size).toBe(2);
    await page.getByText('Search engines', { exact: true }).click();
    const activity = page.getByRole('region', { name: 'Search engine activity' });
    const found = activity.getByRole('button', { name: /NZBIndex.*found/i });
    await expect(found).toBeVisible();
    const name = await found.locator('.lane-name').boundingBox();
    const track = await found.locator('.lane-track').boundingBox();
    expect(track!.y).toBeGreaterThanOrEqual(name!.y + name!.height);
    await expect(found.locator('.lane-fill')).toHaveCSS('background-color', await themeColor(page, '--verdigris'));
    await expect(activity.locator('img')).toHaveCount(2);
    await expect.poll(() => activity.locator('img').evaluateAll((images) => images.every((node) =>
      node instanceof HTMLImageElement && node.alt === '' && node.naturalWidth > 0
      && new URL(node.src).origin === window.location.origin,
    ))).toBe(true);
    await page.screenshot({ path: testInfo.outputPath(`search-engine-activity-and-merged-result-${colorScheme}.png`), fullPage: true, animations: 'disabled' });
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
    await checkAccessibility(page);
  });
}

for (const colorScheme of ['dark', 'light'] as const) {
  test(`History shows every result engine and distinct failure status in ${colorScheme} theme`, async ({ page }, testInfo) => {
    await page.emulateMedia({ colorScheme });
    await page.setViewportSize({ width: 320, height: 844 });
    await mockAPI(page);
    const entries: Job[] = [
      {
        ...job,
        query: { ...job.query, title: 'Multiple finders', firstHit: false },
        engines: {
          binsearch: { status: 'found', count: 1, durationMs: 20 },
          easynews: { status: 'found', count: 2, durationMs: 30 },
          nzbindex: { status: 'none', count: 0, durationMs: 40 },
          nzbking: { status: 'error', count: 0, durationMs: 50 },
        },
        results: [
          { ...job.results[0], engines: ['easynews', 'directsearch'], postedAt: '2023-11-02T15:10:00Z' },
          { ...job.results[0], id: resultId + '2', engines: ['easynews'], postedAt: '2023-11-04T06:15:00Z' },
        ],
        hit: { engine: 'easynews', resultId },
      },
      {
        ...job, id: jobId + '-one', query: { ...job.query, title: 'Single posting date' },
        results: [
          { ...job.results[0], postedAt: '2023-11-02T15:10:00Z' },
          { ...job.results[0], id: resultId + '-unknown', postedAt: '0001-01-01T00:00:00Z' },
        ],
      },
      ...([
        ['Legacy result', 'done'],
        ['Failed search', 'failed'],
        ['Active search', 'running'],
        ['Cancelled search', 'cancelled'],
        ['Empty search', 'done'],
      ] as const).map(([title, status], index) => ({
        ...job,
        id: jobId + index,
        status,
        query: { ...job.query, title },
        engines: {},
        results: [],
        hit: title === 'Legacy result' ? { engine: 'nzbking', resultId } : undefined,
      })),
    ];
    await page.route(/\/api\/v1\/history(?:\?|$)/, (route) => route.fulfill({
      json: { items: entries.map((entry) => ({ job: entry, sends: [] })) },
    }));
    await page.goto('/history');

    const row = (title: string) => page.getByRole('row').filter({
      has: page.getByRole('link', { name: title, exact: true }),
    });
    const badges = row('Multiple finders').getByRole('list', { name: 'Engines that found results' }).getByRole('listitem');
    await expect(badges).toHaveText(['BinSearch', 'Direct search', 'Easynews']);
    await expect(badges.first()).toHaveCSS('white-space', 'nowrap');
    const badgeColors = await badges.evaluateAll((elements) => elements.map((element) => getComputedStyle(element).color));
    expect(new Set(badgeColors).size).toBe(3);
    await expect(page.getByRole('columnheader', { name: 'Searched' })).toHaveCount(1);
    await expect(row('Multiple finders').getByText(/Posted Nov 2\s*–\s*4, 2023/)).toBeVisible();
    await expect(row('Single posting date').getByText('Posted Nov 2, 2023')).toHaveAttribute('title', /3:10:00\sPM UTC/);
    await expect(row('Legacy result').getByText(/Posted/)).toHaveCount(0);
    await expect(row('Legacy result').getByRole('listitem')).toHaveText('NZBKing');
    await expect(row('Failed search').getByText('Failed', { exact: true })).toHaveCSS(
      'color', await themeColor(page, '--signal-text'),
    );
    await expect(row('Active search').getByText('Searching')).toBeVisible();
    await expect(row('Cancelled search').getByText('Cancelled', { exact: true })).toBeVisible();
    await expect(row('Empty search').getByText('Nothing found')).toBeVisible();
    await page.screenshot({ path: testInfo.outputPath(`history-outcomes-${colorScheme}.png`), fullPage: true, animations: 'disabled' });
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
    await checkAccessibility(page);
  });
}

test('Opening a saved search connects events while its exact send records load', async ({ page }) => {
  await mockAPI(page);
  let releaseSends = () => {};
  const sendReady = new Promise<void>((resolve) => { releaseSends = resolve; });
  await page.route(`**/api/v1/jobs/${jobId}/sends`, async (route) => {
    await sendReady;
    return route.fulfill({ json: [
      { ...send, id: 'new-send', status: 'completed', sentAt: '2026-11-18T18:20:00.123Z' },
      send,
    ] });
  });
  let historyReads = 0;
  await page.route('**/api/v1/history?*', (route) => {
    historyReads++;
    return route.fulfill({ json: { items: [] } });
  });
  const events = page.waitForRequest((request) => request.url().endsWith(`/api/v1/jobs/${jobId}/events`));
  const sends = page.waitForRequest((request) => request.url().endsWith(`/api/v1/jobs/${jobId}/sends`));
  try {
    await page.goto(`/jobs/${jobId}`);
    await expect(page.getByText('1 post found', { exact: true })).toBeVisible();
    await Promise.all([events, sends]);
    await expect(page.locator('.result-actions').getByText('Completed', { exact: true })).toHaveCount(0);
  } finally {
    releaseSends();
  }
  await expect(page.locator('.result-actions').getByText('Completed', { exact: true })).toBeVisible();
  expect(historyReads).toBe(0);
});

test('The coverage grid shows an exact one-position failure in a large group', async ({ page }, testInfo) => {
  await mockAPI(page);
  const first = 9007199254741000n;
  const last = first + 149999999n;
  const failed = first + 12499n;
  await page.route('**/api/v1/providers', (route) => route.fulfill({ json: [{ name: 'primary', host: 'news.example.net', connections: 4 }] }));
  await page.route('**/api/v1/header-archive', (route) => route.fulfill({ json: { state: 'ready', datasets: [] } }));
  await page.route('**/api/v1/providers/primary/groups/coverage', (route) => route.fulfill({ json: {
    estimatedArticles: 150000000, firstArticle: String(first), lastArticle: String(last),
  } }));
  await page.route('**/api/v1/providers/primary/groups/archive?*', (route) => route.fulfill({ json: {
    state: 'idle', scannedPositions: 0, targetPositions: 0, fetchedHeaders: 0, reusedPositions: 0, storedBytes: 0, elapsedMs: 0,
    failedRanges: [{ first: Number(failed), last: Number(failed), firstPosition: String(failed), lastPosition: String(failed), attempts: 3, lastError: 'Fixture failed to fetch', updatedAt: createdAt }],
  } }));
  await page.goto('/headers');
  const grid = page.getByRole('region', { name: 'Article position coverage grid' });
  await grid.getByText('Coverage grid', { exact: true }).click();
  const failedCell = grid.locator('.cell-failed');
  await expect(failedCell).toHaveCount(1);
  await failedCell.hover();
  await expect(grid.locator('.grid-detail')).toContainText('Positions 9,007,199,254,741,000–9,007,199,254,753,499');
  await expect(grid.locator('.grid-detail')).toContainText('Failed · <0.1% of bucket failed');
  await expect(grid.locator('.grid-detail')).toContainText('Fixture failed to fetch');
  await grid.screenshot({ path: testInfo.outputPath('archive-coverage-failed-range.png'), animations: 'disabled' });
});

test('History refreshes running searches despite a stalled SABnzbd status request', async ({ page }) => {
  await mockAPI(page);
  await page.clock.install();
  const running: Job = { ...job, status: 'running', engines: {}, results: [], hit: undefined, finishedAt: undefined };
  let historyReads = 0;
  let statusReads = 0;
  await page.route(/\/api\/v1\/history(?:\?|$)/, (route) => {
    historyReads++;
    return route.fulfill({ json: { items: [{ job: running, sends: [send] }] } });
  });
  await page.route(`**/api/v1/jobs/${jobId}`, (route) => {
    statusReads++;
    if (statusReads === 1) return route.fulfill({ status: 503, json: { error: { message: 'Temporary failure' } } });
    return route.fulfill({ json: job });
  });
  let downloadReads = 0;
  let finishDownload = () => {};
  const downloadReady = new Promise<void>((resolve) => { finishDownload = resolve; });
  await page.route(`**/api/v1/sab/status/${send.nzoId}`, async (route) => {
    downloadReads++;
    await downloadReady;
    return route.fulfill({ json: { status: 'completed', percent: 100 } });
  });
  await page.goto('/history');
  const row = page.getByRole('row').filter({ has: page.getByRole('link', { name: job.query.title, exact: true }) });
  await expect(row.getByText('Searching', { exact: true })).toBeVisible();
  await expect.poll(() => statusReads).toBe(1);
  await expect.poll(() => downloadReads).toBe(1);
  try {
    await page.clock.runFor(3000);
    await expect(row.getByRole('list', { name: 'Engines that found results' })).toContainText('NZBIndex');
    await expect(row.getByText('Paused', { exact: true })).toBeVisible();
  } finally {
    finishDownload();
  }
  await expect(row.getByText('Completed', { exact: true })).toBeVisible();
  await page.clock.runFor(3000);
  expect(statusReads).toBe(2);
  expect(historyReads).toBe(1);
});

test('History caps concurrent SABnzbd requests and backs off old unknown sends', async ({ page }) => {
  await mockAPI(page);
  const now = new Date('2026-11-20T18:20:00Z');
  await page.clock.install({ time: now });
  const sends = Array.from({ length: 6 }, (_, index) => ({
    ...send, id: `send-${index}`, nzoId: `download-${index}`, name: `Fixture ${index}`,
  }));
  await page.route('**/api/v1/history?*', (route) => route.fulfill({ json: { items: [{ job, sends }] } }));
  const reads: string[] = [];
  let releaseRequests = () => {};
  const ready = new Promise<void>((resolve) => { releaseRequests = resolve; });
  await page.route('**/api/v1/sab/status/*', async (route) => {
    reads.push(new URL(route.request().url()).pathname.split('/').at(-1)!);
    await ready;
    return route.fulfill({ json: { status: 'unknown' } });
  });
  try {
    await page.goto('/history');
    await expect.poll(() => reads).toHaveLength(4);
    await page.clock.runFor(6000);
    expect(reads).toHaveLength(4);
  } finally {
    releaseRequests();
  }
  await expect(page.getByText('Unknown', { exact: true })).toHaveCount(4);
  await page.clock.runFor(3000);
  await expect(page.getByText('Unknown', { exact: true })).toHaveCount(6);
  await page.clock.runFor(30000);
  expect(reads).toHaveLength(6);
});

test('clear history confirms permanent deletion across filters and can retry while work is active', async ({ page }) => {
  await mockAPI(page);
  let attempts = 0;
  const historyFilters: (string | null)[] = [];
  const busyMessage = 'Wait for active searches, sends, and checks to finish, then try again.';
  await page.route(/\/api\/v1\/history(?:\?|$)/, async (route) => {
    const request = route.request();
    const query = new URL(request.url()).searchParams;
    if (request.method() === 'DELETE') {
      expect(query.toString()).toBe('');
      attempts++;
      if (attempts === 1) {
        return route.fulfill({ status: 409, json: { error: { code: 'history_busy', message: busyMessage } } });
      }
      return route.fulfill({ status: 204 });
    }
    historyFilters.push(query.get('q'));
    return route.fulfill({ json: { items: attempts > 1 || query.has('q') ? [] : [{ job, sends: [send] }] } });
  });
  await page.goto('/history');
  await expect(page.getByRole('table', { name: 'Search history' })).toBeVisible();
  const filter = page.getByRole('searchbox', { name: 'Filter by header or title' });
  await filter.fill('nothing matches');
  await filter.press('Enter');
  await expect(page.getByText('No searches match this filter.')).toBeVisible();

  const trigger = page.getByRole('button', { name: 'Clear history', exact: true });
  const dialog = page.getByRole('dialog', { name: 'Clear history', exact: true });
  await trigger.press('Enter');
  await expect(dialog).toBeVisible();
  await expect(dialog.getByText(/Old job links will stop working/)).toBeVisible();
  await expect(dialog.getByText(/Downloads already queued in SABnzbd will stay there/)).toBeVisible();
  const cancel = dialog.getByRole('button', { name: 'Cancel', exact: true });
  await expect(cancel).toBeFocused();
  await checkAccessibility(page);
  await cancel.press('Enter');
  await expect(dialog).toBeHidden();
  await expect(trigger).toBeFocused();
  expect(attempts).toBe(0);

  await trigger.press('Enter');
  const confirm = dialog.getByRole('button', { name: 'Clear history', exact: true });
  await confirm.press('Enter');
  await expect(dialog.getByRole('alert')).toHaveText(busyMessage);
  await expect(filter).toHaveValue('nothing matches');
  await confirm.press('Enter');
  await expect(dialog).toBeHidden();
  await expect(page.getByText('No searches yet. Searches you run show up here.')).toBeVisible();
  await expect(filter).toHaveValue('');
  expect(historyFilters.at(-1)).toBeNull();
  expect(attempts).toBe(2);
});

test('Search again from a saved result replays the job on the server', async ({ page }) => {
  const { searches } = await mockAPI(page);
  const replayId = '01ARZ3NDEKTSV4RRFFQ69G5FAA';
  let replayRequests = 0;
  await page.route(`**/api/v1/jobs/${jobId}/repeat`, (route) => {
    replayRequests++;
    expect(route.request().method()).toBe('POST');
    expect(route.request().postData()).toBeNull();
    return route.fulfill({ status: 201, json: { ...job, id: replayId, status: 'running', results: [], hit: undefined } });
  });
  await page.goto(`/jobs/${jobId}`);
  await page.getByRole('button', { name: 'Search again', exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`/jobs/${replayId}$`));
  await expect(page.getByText('Searching for posts…')).toBeVisible();
  expect(replayRequests).toBe(1);
  expect(searches).toEqual([]);
});

test('short Send drawer keeps Close and the form reachable with a long subject', async ({ page }) => {
  await mockAPI(page);
  await page.setViewportSize({ width: 390, height: 390 });
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const longJob = { ...job, results: [{ ...job.results[0], subject: 'Example Audiobook EXAMPLE123 ' + 'Vol. 1–12 Full Cast Enhanced Edition '.repeat(14) }] };
  await page.route(`**/api/v1/jobs/${jobId}`, (route) => route.fulfill({ json: longJob }));
  await page.route(`**/api/v1/jobs/${jobId}/events`, (route) => route.fulfill({
    contentType: 'text/event-stream', body: `event: snapshot\ndata: ${JSON.stringify(longJob)}\n\n`,
  }));
  await page.goto(`/jobs/${jobId}`);
  await page.getByRole('button', { name: 'Send to SABnzbd', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Send to SABnzbd' });
  await expect(dialog.getByRole('button', { name: 'Close' })).toBeInViewport({ ratio: 1 });
  const name = dialog.getByLabel('Name', { exact: true });
  await expect(name).toBeInViewport({ ratio: 1 });
  await name.fill('Revised title');
  await expect(name).toHaveValue('Revised title');
  await dialog.getByLabel('Start paused').check();
  await expect(dialog.getByLabel('Start paused')).toBeChecked();
});

test('Send & Close appears only for source-linked jobs, sends, and closes the tab', async ({ page }) => {
  const { sent } = await mockAPI(page);
  await page.addInitScript(() => {
    (window as unknown as { closeCalls: number }).closeCalls = 0;
    window.close = () => { (window as unknown as { closeCalls: number }).closeCalls++; };
  });
  const linkedJob: Job = { ...job, query: { ...job.query, sourceUrl: 'https://abook.link/d/101/1', sourceBoard: 'fantasy-4' } };
  await page.route(`**/api/v1/jobs/${jobId}`, (route) => route.fulfill({ json: linkedJob }));
  await page.route(`**/api/v1/jobs/${jobId}/events`, (route) => route.fulfill({
    contentType: 'text/event-stream', body: `event: snapshot\ndata: ${JSON.stringify(linkedJob)}\n\n`,
  }));
  await page.goto(`/jobs/${jobId}`);
  await page.getByRole('button', { name: 'Send to SABnzbd', exact: true }).first().click();
  const drawer = page.getByRole('dialog', { name: 'Send to SABnzbd' });
  const closeSend = drawer.getByRole('button', { name: 'Send & Close', exact: true });
  await expect(closeSend).toBeVisible();
  await closeSend.click();
  await expect.poll(() => sent.length).toBe(1);
  await expect.poll(() => page.evaluate(() => (window as unknown as { closeCalls: number }).closeCalls)).toBe(1);
  await expect(drawer).not.toBeVisible();
});

test('Send & Close stays hidden for jobs without a forum source', async ({ page }) => {
  await mockAPI(page);
  await page.goto(`/jobs/${jobId}`);
  await page.getByRole('button', { name: 'Send to SABnzbd', exact: true }).first().click();
  const drawer = page.getByRole('dialog', { name: 'Send to SABnzbd' });
  await expect(drawer).toBeVisible();
  await expect(drawer.getByRole('button', { name: 'Send & Close', exact: true })).toHaveCount(0);
  await expect(drawer.getByRole('button', { name: 'Download NZB', exact: true })).toBeVisible();
});

test('a failed NZB download shows its error in the result row', async ({ page }) => {
  await mockAPI(page);
  let downloads = 0;
  await page.route(`**/api/v1/results/${resultId}/nzb`, (route) => {
    if (++downloads === 1) return route.fulfill({ status: 502, json: { error: { message: 'NZB source is unavailable.' } } });
    return route.fulfill({ contentType: 'application/x-nzb', body: '<nzb/>' });
  });
  await page.goto(`/jobs/${jobId}`);
  const row = page.getByRole('row').filter({ has: page.getByRole('button', { name: 'Example Audiobook EXAMPLE123' }) });
  const download = row.getByRole('button', { name: 'Download NZB', exact: true });
  await download.click();
  await expect(row.getByRole('alert')).toContainText('NZB source is unavailable.');
  const downloaded = page.waitForEvent('download');
  await download.click();
  await downloaded;
  await expect(row.getByRole('alert')).toHaveCount(0);
});

test('keyboard search queues a paused result and restores focus after closing the drawer', async ({ page }) => {
  const { sent, searches } = await mockAPI(page);
  await page.goto('/search');
  await page.getByLabel('Header', { exact: true }).fill('EXAMPLE123');
  await page.getByRole('button', { name: 'Search', exact: true }).press('Enter');
  const open = page.getByRole('button', { name: 'Send to SABnzbd', exact: true }).first();
  await expect(open).toBeVisible();
  await open.press('Enter');
  const drawer = page.getByRole('dialog');
  await expect(drawer).toBeVisible();
  await expect(drawer.getByLabel('Password', { exact: true })).toHaveAttribute('type', 'text');
  await expect(drawer.getByRole('combobox', { name: 'Category', exact: true }).locator('option'))
    .toHaveText(['SABnzbd default', 'test', 'audio']);
  await drawer.press('Escape');
  await expect(drawer).not.toBeVisible();
  await expect(open).toBeFocused();
  await open.press('Enter');
  await drawer.getByLabel('Start paused').check();
  await drawer.getByRole('button', { name: 'Send to SABnzbd', exact: true }).press('Enter');
  await expect.poll(() => sent).toEqual([expect.objectContaining({ paused: true })]);
  expect(searches).toEqual([expect.objectContaining({ header: 'EXAMPLE123' })]);
});

test('Send offers only live selected categories and bypasses a hidden app default explicitly', async ({ page }) => {
  const { sent } = await mockAPI(page, {
    sabConfigured: true, checksAvailable: true, sabDefaultCategory: 'audio',
    sabVisibleCategories: ['test', 'removed'],
  });
  await page.goto('/search?header=EXAMPLE123&cat=audio');
  await page.getByRole('button', { name: 'Send to SABnzbd', exact: true }).first().click();
  const drawer = page.getByRole('dialog', { name: 'Send to SABnzbd' });
  const category = drawer.getByRole('combobox', { name: 'Category', exact: true });
  await expect(category.locator('option')).toHaveText(['SABnzbd default', 'test']);
  await expect(drawer.getByText(/The category requested by this link is not available/)).toBeVisible();
  await expect(category).toHaveValue('');
  await drawer.getByRole('button', { name: 'Send to SABnzbd', exact: true }).click();
  await expect.poll(() => sent.map((entry) => entry.category)).toEqual(['']);
});

test('Send keeps an allowed link category and describes the app default', async ({ page }) => {
  const { sent } = await mockAPI(page, {
    sabConfigured: true, checksAvailable: true, sabDefaultCategory: 'audio',
    sabVisibleCategories: ['audio', 'test'],
  });
  await page.goto('/search?header=EXAMPLE123&cat=test');
  await page.getByRole('button', { name: 'Send to SABnzbd', exact: true }).first().click();
  const drawer = page.getByRole('dialog', { name: 'Send to SABnzbd' });
  const category = drawer.getByRole('combobox', { name: 'Category', exact: true });
  await expect(category.locator('option')).toHaveText(['Default (audio)', 'test', 'audio']);
  await expect(category).toHaveValue('test');
  await drawer.getByRole('button', { name: 'Send to SABnzbd', exact: true }).click();
  await expect.poll(() => sent.map((entry) => entry.category)).toEqual(['test']);
});

test('Send keeps an explicit wildcard default when the live category list is unavailable', async ({ page }) => {
  const { sent } = await mockAPI(page, {
    sabConfigured: true, checksAvailable: true, sabDefaultCategory: 'audio',
    sabVisibleCategories: ['test'],
  });
  await page.route('**/api/v1/sab/categories', (route) => route.fulfill({ status: 502 }));
  await page.goto('/search?header=EXAMPLE123&cat=*');
  await page.getByRole('button', { name: 'Send to SABnzbd', exact: true }).first().click();
  const drawer = page.getByRole('dialog', { name: 'Send to SABnzbd' });
  await expect(drawer.getByRole('combobox', { name: 'Category', exact: true }).locator('option')).toHaveText(['SABnzbd default']);
  await expect(drawer.getByText(/Categories are unavailable/)).toBeVisible();
  await drawer.getByRole('button', { name: 'Send to SABnzbd', exact: true }).click();
  await expect.poll(() => sent.map((entry) => entry.category)).toEqual(['*']);
});

for (const scenario of [
  { name: 'mapped', slug: 'kids-children-12', visible: ['audio', 'test'], expected: 'test' },
  { name: 'explicit', slug: 'kids-children-12', visible: ['audio', 'test'], explicit: '&cat=audio', expected: 'audio' },
  { name: 'hidden', slug: 'kids-children-12', visible: ['audio'], expected: '' },
  { name: 'removed', slug: 'kids-children-12', visible: [], live: ['*', 'audio'], expected: '' },
  { name: 'unmapped', slug: 'fiction-32', visible: [], expected: '' },
]) {
  test(`Send category for an abook.link board with a ${scenario.name} category`, async ({ page }) => {
    const { sent } = await mockAPI(page, {
      sabConfigured: true, checksAvailable: true, sabDefaultCategory: 'audio',
      sabAbookCategoryMappings: ['kids-children-12=test'],
      sabVisibleCategories: scenario.visible,
    });
    if (scenario.live) await page.route('**/api/v1/sab/categories', (route) => route.fulfill({ json: scenario.live }));
    const address = new URLSearchParams({
      header: 'EXAMPLE123', source_url: 'https://abook.link/d/101', source_board: scenario.slug,
    });
    await page.goto(`/search?${address}${scenario.explicit ?? ''}`);
    await page.getByRole('button', { name: 'Send to SABnzbd', exact: true }).first().click();
    const drawer = page.getByRole('dialog', { name: 'Send to SABnzbd' });
    const category = drawer.getByRole('combobox', { name: 'Category', exact: true });
    await expect(category).toBeEnabled();
    await expect(category).toHaveValue(scenario.expected);
    expect(sent).toEqual([]);
    if (scenario.name === 'hidden' || scenario.name === 'removed') {
      await expect(drawer.getByText(/mapped category is unavailable/)).toBeVisible();
    }
    if (scenario.name === 'mapped') {
      await drawer.getByRole('button', { name: 'Send to SABnzbd', exact: true }).click();
      await expect.poll(() => sent.map((entry) => entry.category)).toEqual(['test']);
    }
  });
}

test('Send offers to remember a category only for a known eligible board', async ({ page }, testInfo) => {
  const capabilities: components['schemas']['Capabilities'] = {
    sabConfigured: true, checksAvailable: false, sabCanRememberBoard: true,
  };
  const { sent } = await mockAPI(page, capabilities);
  const mappingRequests: unknown[] = [];
  await page.route(`**/api/v1/results/${resultId}/board-category`, (route) => {
    expect(sent).toHaveLength(0);
    mappingRequests.push(route.request().postDataJSON());
    capabilities.sabAbookCategoryMappings = ['kids-children-12=audio'];
    return route.fulfill({ status: 204 });
  });
  const board = 'kids-children-12';
  await page.goto('/search?header=EXAMPLE123');
  const drawer = page.getByRole('dialog', { name: 'Send to SABnzbd' });
  const remember = drawer.getByRole('checkbox', { name: 'Remember this category for this board' });
  await page.getByRole('button', { name: 'Send to SABnzbd', exact: true }).first().click();
  await drawer.getByRole('combobox', { name: 'Category', exact: true }).selectOption('audio');
  await expect(drawer.getByText('abook.link board')).toHaveCount(0);
  await expect(remember).toHaveCount(0);

  const source = new URLSearchParams({ header: 'EXAMPLE123', source_url: 'https://abook.link/d/101', source_board: board });
  await page.goto(`/search?${source}`);
  await page.getByRole('button', { name: 'Send to SABnzbd', exact: true }).first().click();
  await expect(drawer.getByRole('link', { name: board })).toHaveAttribute('href', 'https://abook.link/t/kids-children-12');
  await expect(remember).toHaveCount(0);
  await drawer.getByRole('combobox', { name: 'Category', exact: true }).selectOption('audio');
  await expect(remember).toBeVisible();
  await expect(remember).not.toBeChecked();
  await drawer.screenshot({ path: testInfo.outputPath('remember-board.png'), animations: 'disabled' });
  await remember.check();
  await drawer.getByRole('button', { name: 'Send to SABnzbd', exact: true }).click();
  await expect.poll(() => sent.map((entry) => entry.category)).toEqual(['audio']);
  expect(mappingRequests).toEqual([{ category: 'audio' }]);

  await page.getByRole('button', { name: 'Send to SABnzbd', exact: true }).first().click();
  await expect(drawer.getByRole('combobox', { name: 'Category', exact: true })).toHaveValue('audio');
  await expect(remember).toHaveCount(0);
});

test('The Send drawer refreshes a board mapping without overriding a category chosen while it loads', async ({ page }) => {
  await mockAPI(page);
  const capabilities = { sabConfigured: true, checksAvailable: false, sabCanRememberBoard: true };
  let requests = 0;
  let release: () => void;
  await page.route('**/api/v1/capabilities', async (route) => {
    if (++requests === 1) return route.fulfill({ json: capabilities });
    await new Promise<void>((resolve) => { release = resolve; });
    return route.fulfill({ json: { ...capabilities, sabAbookCategoryMappings: ['kids-children-12=test'] } });
  });
  const source = new URLSearchParams({ header: 'EXAMPLE123', source_url: 'https://abook.link/d/101', source_board: 'kids-children-12' });
  await page.goto(`/search?${source}`);
  const open = page.getByRole('button', { name: 'Send to SABnzbd', exact: true }).first();
  const drawer = page.getByRole('dialog', { name: 'Send to SABnzbd' });
  const category = drawer.getByRole('combobox', { name: 'Category', exact: true });
  await open.click();
  await expect.poll(() => requests).toBe(2);
  await expect(drawer.getByText('Loading the saved board category…')).toBeVisible();
  release!();
  await expect(category).toHaveValue('test');
  await drawer.getByRole('button', { name: 'Close', exact: true }).click();

  await open.click();
  await expect.poll(() => requests).toBe(3);
  await category.selectOption('audio');
  const refreshed = page.waitForResponse('**/api/v1/capabilities');
  release!();
  await refreshed;
  await expect(category).toHaveValue('audio');
});

test('A failed board rule save leaves the result unsent and allows a single ordinary send', async ({ page }) => {
  const { sent } = await mockAPI(page, { sabConfigured: true, checksAvailable: false, sabCanRememberBoard: true });
  await page.route(`**/api/v1/results/${resultId}/board-category`, (route) =>
    route.fulfill({ status: 409, json: { error: { message: 'Settings are locked.' } } }));
  const source = new URLSearchParams({ header: 'EXAMPLE123', source_url: 'https://abook.link/d/101', source_board: 'kids-children-12' });
  await page.goto(`/search?${source}`);
  await page.getByRole('button', { name: 'Send to SABnzbd', exact: true }).first().click();
  const drawer = page.getByRole('dialog', { name: 'Send to SABnzbd' });
  await drawer.getByRole('combobox', { name: 'Category', exact: true }).selectOption('audio');
  const remember = drawer.getByRole('checkbox', { name: 'Remember this category for this board' });
  await remember.check();
  const submit = drawer.getByRole('button', { name: 'Send to SABnzbd', exact: true });
  await submit.click();
  await expect(drawer.getByRole('alert')).toContainText('Settings are locked.');
  expect(sent).toEqual([]);
  await remember.uncheck();
  await submit.click();
  await expect.poll(() => sent.map((entry) => entry.category)).toEqual(['audio']);
});

test('Search shows links for a valid original post and board in the form and saved result', async ({ page }) => {
  await mockAPI(page);
  const sourceUrl = 'https://abook.link/d/101/2';
  const sourceBoard = 'kids-children-12';
  await page.route(`**/api/v1/jobs/${jobId}`, (route) => route.fulfill({
    json: { ...job, query: { ...job.query, sourceUrl, sourceBoard } },
  }));
  const source = page.getByRole('group', { name: 'Forum source' });
  const post = source.getByRole('link', { name: 'Original post on abook.link' });
  const board = source.getByRole('link', { name: 'Board kids-children-12' });
  const input = new URLSearchParams({ header: 'EXAMPLE123', auto: '0', source_url: sourceUrl });
  await page.setViewportSize({ width: 320, height: 844 });
  await page.goto(`/search?${input}`);
  await expect(post).toHaveAttribute('href', sourceUrl);
  await expect(board).toHaveCount(0);

  input.set('source_board', sourceBoard);
  await page.goto(`/search?${input}`);
  await expect(board).toHaveAttribute('href', 'https://abook.link/t/kids-children-12');
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);

  await page.goto(`/jobs/${jobId}`);
  await expect(post).toHaveAttribute('href', sourceUrl);
  await expect(board).toHaveAttribute('href', 'https://abook.link/t/kids-children-12');

  input.set('source_url', 'https://abook.link.example.net/d/101');
  await page.goto(`/search?${input}`);
  await expect(source).toHaveCount(0);
});

test('Downloads settings save only selected live SABnzbd categories', async ({ page }, testInfo) => {
  await page.setViewportSize({ width: 320, height: 844 });
  const { changes } = await mockAPI(page);
  await page.goto('/settings');
  await expect(page.getByRole('region', { name: 'Providers', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await expect(page.getByRole('region', { name: 'Providers', exact: true })).toBeHidden();
  const choices = page.getByRole('group', { name: 'Visible categories', exact: true });
  await expect(choices.getByRole('checkbox')).toHaveCount(2);
  await expect(choices.getByRole('checkbox', { checked: true })).toHaveCount(0);
  await choices.getByRole('checkbox', { name: 'test' }).check();
  const mapping = page.getByRole('group', { name: 'abook.link board mappings' });
  await expect(mapping.getByLabel('SABnzbd category').locator('option')).toHaveText(['Choose a category', 'test']);
  await mapping.getByLabel('Forum board slug').fill('kids-children-12');
  await mapping.getByLabel('SABnzbd category').selectOption('test');
  await mapping.getByRole('button', { name: 'Add mapping' }).click();
  await expect(page.getByRole('button', { name: 'Remove mapping for kids-children-12' })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  await checkAccessibility(page);
  const settingsChanges = page.getByRole('group', { name: 'Settings changes' });
  const save = settingsChanges.getByRole('button', { name: 'Save changes' });
  await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
  expect(await page.evaluate(() => window.scrollY)).toBeGreaterThan(0);
  await expect(save).toBeInViewport();
  await expect(settingsChanges.getByRole('button', { name: 'Discard edits' })).toBeInViewport();
  await page.screenshot({ path: testInfo.outputPath('downloads-category-mapping-phone.png'), animations: 'disabled' });
  await page.getByRole('button', { name: 'Advanced', exact: true }).click();
  await expect(save).toBeInViewport();
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Remove mapping for kids-children-12' })).toBeVisible();
  await save.click();
  expect(changes).toEqual([{ sabnzbd: { visible_categories: ['test'], abook_category_mappings: ['kids-children-12=test'] } }]);
  await page.getByRole('button', { name: 'Edit connection in Connections' }).click();
  await expect(page).toHaveURL(/section=connections#sabnzbd-setup$/);
  await expect(page.getByRole('region', { name: 'Connection setup', exact: true })).toBeVisible();
  await expect(page.getByText('Configure a setup key', { exact: true })).toBeFocused();
});

test('Settings retries an unavailable SABnzbd category lookup in Downloads', async ({ page }) => {
  await mockAPI(page);
  let attempts = 0;
  await page.route('**/api/v1/sab/categories', (route) => {
    attempts++;
    if (attempts > 1) return route.fallback();
    return route.fulfill({ status: 503, json: { error: { message: 'SABnzbd is temporarily unavailable.' } } });
  });
  await page.goto('/settings?section=downloads');
  await expect(page.getByText('SABnzbd is temporarily unavailable.')).toBeVisible();
  await page.getByRole('button', { name: 'Retry SABnzbd connection' }).click();
  await expect(page.getByText('API key verified')).toBeVisible();
  await expect(page.getByRole('group', { name: 'Visible categories' }).getByRole('checkbox')).toHaveCount(2);
  expect(attempts).toBe(2);
});

test('Settings keeps direct URLs and preserves drafts through browser section history', async ({ page }) => {
  await mockAPI(page);
  await page.goto('/settings?section=search');
  const firstHit = page.getByLabel('Stop at first hit', { exact: true });
  await firstHit.uncheck();
  await page.getByRole('button', { name: 'Direct search', exact: true }).click();
  await expect(page).toHaveURL(/section=directsearch$/);
  await page.goBack();
  await expect(firstHit).not.toBeChecked();
  const navigating = page.waitForEvent('dialog').then(async (dialog) => {
    expect(dialog.type()).toBe('beforeunload');
    await dialog.dismiss();
  });
  await page.getByRole('link', { name: 'History', exact: true }).click({ noWaitAfter: true });
  await navigating;
  await expect(page).toHaveURL(/section=search$/);
  await page.getByRole('button', { name: 'Discard edits' }).click();
  await expect(firstHit).toBeChecked();
  await page.goto('/settings#sabnzbd-setup');
  await expect(page.getByText('Configure a setup key', { exact: true })).toBeFocused();
  await page.goto('/settings#abook-link');
  await expect(page.getByRole('heading', { name: 'abook.link', exact: true })).toBeVisible();
});

test('Settings finder includes Shortcuts and the archive schedule context', async ({ page }) => {
  await mockAPI(page);
  await page.goto('/settings');
  const finder = page.getByRole('searchbox', { name: 'Find a setting' });
  await finder.fill('bookmarklet');
  await expect(page.getByRole('link', { name: 'nzb-scout bookmarklet' })).toBeVisible();
  await expect(page.getByText('No settings match your search.')).toHaveCount(0);
  await finder.fill('run time');
  const schedule = page.getByLabel('Header archive schedule', { exact: true });
  const time = page.getByLabel('Run time', { exact: true });
  await expect(schedule).toHaveValue('off');
  await expect(time).toBeHidden();
  await schedule.selectOption('nightly');
  await expect(time).toBeVisible();
  await page.getByRole('button', { name: 'Discard edits' }).click();
});

test('Settings diagnostics open the matching engine configuration', async ({ page }) => {
  await mockAPI(page);
  await page.route('**/api/v1/engines', (route) => route.fulfill({ json: [
    { name: 'binsearch', enabled: true, order: 1 },
  ] }));
  await page.goto('/settings?section=search');
  await page.getByRole('link', { name: 'Configure BinSearch' }).click();
  await expect(page).toHaveURL(/section=search#setting-engines\.binsearch\.enabled$/);
  const enabled = page.getByLabel('BinSearch enabled', { exact: true });
  await expect(enabled).toBeVisible();
  await expect(page.locator('[id="setting-engines.binsearch.enabled"]')).toBeFocused();
  await page.reload();
  await expect(enabled).toBeVisible();
});

test('reduced motion keeps the sweep and send drawer static', async ({ page }) => {
  await page.setViewportSize({ width: 768, height: 900 });
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await mockAPI(page);
  await page.goto(`/jobs/${jobId}`);
  await page.getByText('Search engines', { exact: true }).click();
  const lane = page.getByRole('button', { name: /NZBIndex.*found/i });
  await expect(lane).toBeVisible();
  await expect(lane).toHaveCSS('animation-duration', '0s');
  await expect(lane).toHaveCSS('transition-duration', '0s');
  await lane.click();
  await expect(page.getByRole('button', { name: 'Clear NZBIndex filter' })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(768);
  await page.getByRole('button', { name: 'Send to SABnzbd', exact: true }).first().click();
  const drawer = page.getByRole('dialog', { name: 'Send to SABnzbd' });
  await expect(drawer).toBeVisible();
  await expect(drawer).toHaveCSS('animation-duration', '0s');
  await expect(drawer).toHaveCSS('transition-duration', '0s');
});

test('the userscript walkthrough has install links and accessible screenshot previews', async ({ page }, testInfo) => {
  await mockAPI(page);
  await page.goto('/user-script');
  const warning = page.locator('.install-status');
  await expect(warning.getByRole('link', { name: 'Violentmonkey' })).toHaveAttribute('href', 'https://violentmonkey.github.io/get-it/');
  await expect(warning.getByRole('link', { name: 'Tampermonkey' })).toHaveAttribute('href', 'https://www.tampermonkey.net/');

  const screenshots = page.getByRole('link', { name: /^Open screenshot of / });
  await expect(screenshots).toHaveCount(4);
  const first = screenshots.first();
  const preview = first.locator('img');
  await expect(preview).toBeHidden();
  await first.hover();
  await expect(preview).toBeVisible();
  await expect.poll(() => preview.evaluate((image: HTMLImageElement) => image.naturalWidth)).toBeGreaterThan(0);

  await page.getByRole('heading', { name: 'Use the script' }).hover();
  await expect(preview).toBeHidden();
  await page.getByRole('link', { name: 'Install abook.link script' }).focus();
  await page.keyboard.press('Tab');
  await expect(page.getByText('How updates work', { exact: true })).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(first).toBeFocused();
  await expect(preview).toBeVisible();

  await page.keyboard.press('Escape');
  await expect(first).toBeFocused();
  await expect(preview).toBeHidden();

  await page.setViewportSize({ width: 1280, height: 720 });
  const last = screenshots.last();
  await last.hover();
  const lastPreview = last.locator('img');
  await expect(lastPreview).toBeVisible();
  const bounds = await lastPreview.boundingBox();
  expect(bounds).not.toBeNull();
  expect(bounds!.y).toBeGreaterThanOrEqual(0);
  expect(bounds!.y + bounds!.height).toBeLessThanOrEqual(720);
  await expect.poll(() => lastPreview.evaluate((image: HTMLImageElement) => image.naturalWidth)).toBeGreaterThan(0);
  await page.screenshot({ path: testInfo.outputPath('userscript-send-preview-desktop.png'), animations: 'disabled' });
  await page.keyboard.press('Escape');
  await expect(lastPreview).toBeHidden();

  const favicon = await page.locator('head link[rel="icon"]').getAttribute('href');
  expect(favicon).toBeTruthy();
  const response = await page.request.get(favicon!);
  expect(response.ok()).toBe(true);
  expect(response.headers()['content-type']).toContain('image/svg+xml');
});

test('the radar logo animates on hover and keyboard focus and respects reduced motion', async ({ page }) => {
  await mockAPI(page);
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.goto('/user-script');
  const logo = page.getByRole('link', { name: /^nzb-scout/ });
  const sweep = logo.locator('.radar-sweep');
  await expect(sweep).toHaveCSS('animation-name', 'none');
  await logo.hover();
  await expect(sweep).not.toHaveCSS('animation-name', 'none');
  await page.getByRole('heading', { name: 'User Script', exact: true }).hover();
  await expect(sweep).toHaveCSS('animation-name', 'none');
  await page.keyboard.press('Tab');
  await page.keyboard.press('Tab');
  await expect(logo).toBeFocused();
  await expect(sweep).not.toHaveCSS('animation-name', 'none');
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await logo.hover();
  await expect(sweep).toHaveCSS('animation-name', 'none');
});

test('a shared search link runs on open and requires confirmation before sending', async ({ page }) => {
  const { sent, searches, oneShots } = await mockAPI(page);
  await page.goto('/search?header=EXAMPLE123&send=1');
  const review = page.getByRole('button', { name: 'Review send' });
  await expect(review).toBeVisible();
  expect(searches).toEqual([expect.objectContaining({ header: 'EXAMPLE123' })]);
  expect(oneShots).toEqual([]);
  expect(sent).toEqual([]);
  await review.click();
  await expect(page.getByRole('dialog')).toBeVisible();
  expect(sent).toEqual([]);
});

test('Search shows URL examples that can prefill the form on a phone', async ({ page }) => {
  const { searches } = await mockAPI(page);
  await page.setViewportSize({ width: 320, height: 844 });
  await page.goto('/search');
  await page.getByText('Search from a URL', { exact: true }).press('Enter');
  const shortcuts = page.getByRole('complementary', { name: 'Search shortcuts' });
  await expect(shortcuts.getByText('/search?header=EXAMPLE123', { exact: true })).toBeVisible();
  const example = shortcuts.getByText('/search?header=EXAMPLE%20POST&title=Example%20Book&password=sample', { exact: true });
  await expect(example).toBeVisible();
  await expect(shortcuts.getByText(/for a space.*for a literal plus sign/)).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  const url = await example.textContent();
  await page.goto(`${url}&auto=0`);
  await expect(page.getByLabel('Header', { exact: true })).toHaveValue('EXAMPLE POST');
  await expect(page.getByRole('textbox', { name: /Title/ })).toHaveValue('Example Book');
  const password = page.getByRole('textbox', { name: /Archive password/ });
  await expect(password).toHaveValue('sample');
  await expect(password).toHaveAttribute('type', 'text');
  expect(searches).toEqual([]);
});

test('the server marker enables one-shot send from a same-origin search link', async ({ page }) => {
  const { sent, searches, oneShots } = await mockAPI(page);
  await page.route((url) => url.pathname === '/search', async (route) => {
    const response = await route.fetch();
    const html = (await response.text()).replace('name="nzb-scout-auto-send" content="0"', 'name="nzb-scout-auto-send" content="1"');
    await route.fulfill({ response, body: html });
  });
  await page.goto('/search?header=EXAMPLE123&send=1&cat=test');
  await expect(page.getByText('Example Audiobook EXAMPLE123', { exact: true })).toBeVisible();
  expect(oneShots.map((params) => Object.fromEntries(params))).toEqual([
    expect.objectContaining({ header: 'EXAMPLE123', send: '1', wait: '0', cat: 'test' }),
  ]);
  expect(searches).toEqual([]);
  expect(sent).toEqual([]);
});

test('theme override survives navigation and reload', async ({ page }) => {
  await mockAPI(page);
  await page.emulateMedia({ colorScheme: 'dark' });
  await page.goto('/');
  await page.getByRole('button', { name: 'Light theme', exact: true }).click();
  await page.getByRole('navigation').getByRole('link', { name: 'Settings' }).click();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
  await page.reload();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
});

test('settings lock environment fields and save file edits for restart', async ({ page }) => {
  const { changes } = await mockAPI(page);
  await page.goto('/settings');
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await expect(page.getByRole('region', { name: 'SABnzbd', exact: true }).getByText('API key verified', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Advanced', exact: true }).click();
  const server = page.locator('details').filter({ has: page.getByText('Server', { exact: true }) });
  await server.getByText('Server', { exact: true }).click();
  await expect(server.getByText('Environment', { exact: true })).toBeVisible();
  await expect(server.getByText('https://nzb.example.net', { exact: true })).toBeVisible();
  await expect(server.getByRole('textbox')).toHaveCount(0);
  await page.getByRole('button', { name: 'Search & engines', exact: true }).click();
  await page.getByRole('checkbox', { name: 'Stop at first hit' }).uncheck();
  await page.getByRole('button', { name: 'Save changes' }).press('Enter');
  await expect(page.getByText('Changes saved. Restart nzb-scout to apply them.')).toBeVisible();
  expect(changes).toEqual([{ search: { first_hit: false } }]);
  await page.getByRole('button', { name: 'Review restart' }).click();
  await expect(page.getByRole('region', { name: 'Server' })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Server', exact: true })).toBeFocused();
});

test('Settings keeps automatic index import out of the archive controls', async ({ page }) => {
  await mockAPI(page);
  await page.goto('/settings');
  await page.getByRole('button', { name: 'Direct search', exact: true }).click();
  await expect(page.getByRole('combobox', { name: 'Header archive schedule' })).toBeVisible();
  await expect(page.getByRole('checkbox', { name: 'Automatically import saved headers' })).toHaveCount(0);
  await page.getByRole('searchbox', { name: 'Find a setting' }).fill('header index auto import');
  await expect(page.getByRole('checkbox', { name: /Header index auto import/i })).toHaveCount(0);
});

test('Settings shows local time and saves the weekly header archive schedule for restart', async ({ page }, testInfo) => {
  const { changes } = await mockAPI(page);
  const now = new Date('2026-12-08T20:45:00Z');
  await page.clock.setFixedTime(now);
  await page.goto('/settings');
  await page.getByRole('button', { name: 'Direct search', exact: true }).click();
  const schedule = page.getByLabel('Header archive schedule', { exact: true });
  const day = page.getByLabel('Run day', { exact: true });
  const clock = page.getByLabel('Run time', { exact: true });
  const zone = page.getByLabel('Time zone', { exact: true });
  await expect(schedule).toHaveValue('off');
  await schedule.selectOption({ label: 'Every 30 minutes' });
  await expect(clock).toHaveCount(0);
  await schedule.selectOption({ label: 'Nightly' });
  await expect(clock).toHaveValue('00:00');
  await expect(zone).toHaveValue('UTC');
  await expect(day).toHaveCount(0);
  await schedule.selectOption({ label: 'Weekly' });
  await day.selectOption({ label: 'Tuesday' });
  await clock.fill('01:45');
  const browserZone = await page.evaluate(() => Intl.DateTimeFormat().resolvedOptions().timeZone);
  await zone.fill(browserZone === 'UTC' ? 'America/Denver' : 'UTC');
  await page.getByRole('button', { name: 'Use browser time zone' }).click();
  await expect(zone).toHaveValue(browserZone);
  await zone.fill('America/Denver');
  const current = await page.evaluate((value) => new Intl.DateTimeFormat(undefined, {
    timeZone: 'America/Denver', hour: 'numeric', minute: '2-digit', timeZoneName: 'short',
  }).format(new Date(value)), now.toISOString());
  await expect(page.getByText('Current time in this zone')).toContainText(current);
  await page.screenshot({ path: testInfo.outputPath('weekly-archive-schedule.png'), fullPage: true, animations: 'disabled' });
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByText('Changes saved. Restart nzb-scout to apply them.')).toBeVisible();
  expect(changes).toEqual([{
    header_archive_schedule: 'weekly',
    header_archive_schedule_weekday: 'tuesday',
    header_archive_schedule_time: '01:45',
    header_archive_schedule_timezone: 'America/Denver',
  }]);
});

test('Settings shows default groups under Direct search and preserves edits across sections and filters', async ({ page }, testInfo) => {
  const { changes } = await mockAPI(page);
  await page.setViewportSize({ width: 320, height: 844 });
  await page.goto('/settings');
  await expect(page.getByRole('region', { name: 'Connection setup' })).toBeVisible();
  await expect(page.getByLabel('Search groups', { exact: true })).toHaveCount(0);
  const finder = page.getByLabel('Find a setting', { exact: true });
  const groups = page.getByRole('list', { name: 'Direct search groups' });
  const entry = page.getByLabel('Search groups', { exact: true });
  await page.getByRole('button', { name: 'Direct search', exact: true }).click();
  await expect(groups.getByText('alt.binaries.mp3.abooks', { exact: true })).toBeVisible();
  await expect(page.getByLabel('NNTP provider', { exact: true })).toHaveValue('primary');
  const tuning = page.getByText('Advanced tuning', { exact: true });
  const batchSize = page.getByLabel('Headers per batch', { exact: true });
  await expect(tuning).toBeVisible();
  await expect(batchSize).toBeHidden();
  const windowInfo = page.getByRole('button', { name: 'About Hours before post date', exact: true });
  const before = page.getByLabel('Hours before post date', { exact: true });
  const after = page.getByLabel('Hours after post date', { exact: true });
  await expect(before).toBeHidden();
  await expect(after).toBeHidden();
  const groupInfo = page.getByRole('button', { name: 'About Search groups', exact: true });
  await expect(groupInfo).toHaveAttribute('aria-expanded', 'false');
  await groupInfo.press('Enter');
  await expect(groupInfo).toHaveAttribute('aria-expanded', 'true');
  await expect(page.getByText('Default newsgroups for Direct search. You can override them on the Search page.')).toBeVisible();
  await tuning.click();
  await expect(before).toHaveValue('12');
  await expect(after).toHaveValue('12');
  await windowInfo.click();
  await expect(groupInfo).toHaveAttribute('aria-expanded', 'true');
  await expect(page.getByText('How many hours to scan before the post date or time you enter.')).toBeVisible();
  await checkAccessibility(page);
  await page.screenshot({ path: testInfo.outputPath('direct-search-settings.png'), fullPage: true, animations: 'disabled' });
  await windowInfo.press('Space');
  await expect(windowInfo).toHaveAttribute('aria-expanded', 'false');
  await tuning.click();
  await finder.fill('direct search step');
  await expect(batchSize).toHaveValue('20000');
  await page.getByRole('button', { name: 'Direct search', exact: true }).click();
  await expect(batchSize).toBeHidden();
  await tuning.click();
  await expect(batchSize).toBeVisible();
  await tuning.click();
  await entry.fill('alt.binaries.fixture');
  await entry.press('Enter');
  await finder.fill('search groups');
  await expect(groups.getByText('alt.binaries.fixture', { exact: true })).toBeVisible();
  await finder.fill('server.base_url');
  await expect(page.getByText('https://nzb.example.net', { exact: true })).toBeVisible();
  await finder.fill('');
  await page.getByRole('button', { name: 'Search & engines', exact: true }).click();
  const engines = page.locator('details').filter({ has: page.getByText('Engines', { exact: true }) });
  await engines.getByText('Engines', { exact: true }).click();
  await expect(groups).toHaveCount(0);
  await expect(page.getByLabel('BinSearch enabled', { exact: true })).toBeVisible();
  await expect(page.getByLabel('BinSearch connections', { exact: true })).toHaveCount(0);
  await page.getByRole('button', { name: 'Advanced', exact: true }).click();
  await page.getByText('Storage', { exact: true }).press('Enter');
  await expect(page.getByText('Header archive directory', { exact: true })).toBeVisible();
  await expect(page.getByText('/header-archive', { exact: true })).toBeVisible();
  await expect(page.getByText('NZBSCOUT_HEADER_ARCHIVE_DIR', { exact: true })).toHaveClass(/\benv-var\b/);
  await page.getByRole('button', { name: 'Direct search', exact: true }).click();
  await expect(groups.getByText('alt.binaries.fixture', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Save changes' }).click();
  expect(changes).toEqual([{ engines: [{ name: 'directsearch', groups: ['alt.binaries.mp3.abooks', 'alt.binaries.fixture'] }] }]);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  await checkAccessibility(page);
});

test('Settings edits and probes unsaved groups on the selected provider', async ({ page }, testInfo) => {
  const { changes } = await mockAPI(page);
  await page.setViewportSize({ width: 320, height: 844 });
  await page.route('**/api/v1/providers', (route) => route.fulfill({ json: [
    { name: 'primary', host: 'news.example.net', connections: 4 },
    { name: 'Backup', host: 'backup.example.net', connections: 4 },
    { name: 'disabled', host: 'disabled.example.net', connections: 4, disabledReason: 'Missing NNTP credentials' },
  ] }));
  const probes: string[] = [];
  const samples: unknown[] = [];
  await page.route('**/api/v1/providers/Backup/groups/sample', (route) => {
    samples.push(route.request().postDataJSON());
    return route.fulfill({ json: {
      estimatedArticles: 12345, sampledPositions: 5000, headerCount: 2400,
      serializedBytes: 480000, durationMs: 450, overview: 'xhdr',
    } });
  });
  await page.route('**/api/v1/providers/Backup/groups/coverage', (route) => {
    const { group } = route.request().postDataJSON() as { group: string };
    probes.push(group);
    if (group === 'alt.binaries.fixture') return route.fulfill({ json: {
      estimatedArticles: 12345,
      firstArticle: '100',
      lastArticle: '12801',
      oldestObservedAt: '2015-06-10T08:30:00Z',
      newestObservedAt: '2026-11-18T18:20:00Z',
    } });
    if (group === 'alt.binaries.empty') return route.fulfill({ json: { estimatedArticles: 0 } });
    if (group === 'alt.binaries.sparse') return route.fulfill({ json: { estimatedArticles: 3, firstArticle: '1', lastArticle: '301' } });
    if (group === 'alt.binaries.partial') return route.fulfill({ json: { estimatedArticles: 12, sampleIncomplete: true } });
    if (probes.filter((item) => item === group).length > 1) {
      return route.fulfill({ status: 502, contentType: 'text/html', body: '<h1>Bad Gateway</h1>' });
    }
    return route.fulfill({ status: 404, json: { error: { message: 'The provider does not carry this group.' } } });
  });
  await page.goto('/settings');
  await page.getByRole('button', { name: 'Direct search', exact: true }).click();
  const entry = page.getByLabel('Search groups', { exact: true });
  await entry.fill('alt.binaries.fixture, alt.binaries.empty, alt.binaries.sparse, alt.binaries.partial');
  await page.getByRole('button', { name: 'Add groups', exact: true }).click();

  const provider = page.getByLabel('NNTP provider', { exact: true });
  const check = (group: string) => page.getByRole('button', { name: `Check coverage for ${group}`, exact: true });
  await expect(provider.locator('option[value="Backup"]')).toHaveText('Backup · backup.example.net');
  await provider.selectOption('disabled');
  await expect(check('alt.binaries.fixture')).toBeDisabled();
  await expect(page.getByRole('region', { name: 'Direct search', exact: true }).getByText('Missing NNTP credentials', { exact: true })).toBeVisible();
  await provider.selectOption('Backup');
  await check('alt.binaries.fixture').click();
  await expect(page.getByText('12,345', { exact: true })).toBeVisible();
  await expect(page.getByText('2015-06-10', { exact: true })).toBeVisible();
  await expect(page.getByText('2026-11-18', { exact: true })).toBeVisible();
  await page.getByLabel('Sample headers for alt.binaries.fixture', { exact: true }).click();
  await page.getByRole('combobox', { name: 'Article positions', exact: true }).selectOption('5000');
  await page.getByRole('button', { name: 'Run sample for alt.binaries.fixture', exact: true }).click();
  await expect(page.getByText('2,400', { exact: true })).toBeVisible();
  await expect(page.getByText(/2\.5 MB/)).toBeVisible();
  expect(samples).toEqual([{ group: 'alt.binaries.fixture', positions: 5000 }]);
  await check('alt.binaries.empty').press('Enter');
  await expect(page.getByText('No articles reported.', { exact: true })).toBeVisible();
  await check('alt.binaries.sparse').click();
  await expect(page.getByText('No dated headers were observed in the sample.', { exact: true })).toBeVisible();
  await check('alt.binaries.partial').click();
  const partial = page.getByRole('listitem').filter({ hasText: 'alt.binaries.partial' });
  await expect(partial.getByText('12', { exact: true })).toBeVisible();
  await expect(partial.getByText(/Date sampling was interrupted/)).toBeVisible();
  await check('alt.binaries.mp3.abooks').click();
  await expect(page.getByText('The provider does not carry this group.', { exact: true })).toBeVisible();
  await check('alt.binaries.mp3.abooks').click();
  await expect(page.getByText(/HTTP 502 without details/)).toBeVisible();
  expect(probes).toEqual(['alt.binaries.fixture', 'alt.binaries.empty', 'alt.binaries.sparse', 'alt.binaries.partial', 'alt.binaries.mp3.abooks', 'alt.binaries.mp3.abooks']);
  expect(changes).toEqual([]);

  await page.getByRole('button', { name: 'Move alt.binaries.fixture earlier', exact: true }).press('Enter');
  const groups = page.getByRole('list', { name: 'Direct search groups' });
  await expect(groups.getByRole('listitem').first().getByText('alt.binaries.fixture', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Remove alt.binaries.empty', exact: true }).click();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  await checkAccessibility(page);
  await page.screenshot({ path: testInfo.outputPath('group-coverage.png'), fullPage: true, animations: 'disabled' });
  await page.getByRole('button', { name: 'Save changes' }).click();
  expect(changes).toEqual([{ engines: [{
    name: 'directsearch', provider: 'Backup', groups: ['alt.binaries.fixture', 'alt.binaries.mp3.abooks', 'alt.binaries.sparse', 'alt.binaries.partial'],
  }] }]);
});

test('Settings probes read-only groups with the pending provider', async ({ page }) => {
  await mockAPI(page);
  await page.route('**/api/v1/config', (route) => route.fulfill({ json: {
    fields: {
      'engines.directsearch.groups': { value: ['alt.binaries.fixture'], source: 'env', editable: false },
      'engines.directsearch.provider': { value: 'primary', pending: 'Backup', source: 'file', editable: true },
    },
    restartRequired: true,
  } }));
  await page.route('**/api/v1/providers', (route) => route.fulfill({ json: [
    { name: 'primary', host: 'news.example.net', connections: 4 },
    { name: 'Backup', host: 'backup.example.net', connections: 4 },
  ] }));
  await page.route('**/api/v1/providers/Backup/groups/coverage', (route) => route.fulfill({ json: { estimatedArticles: 12 } }));
  await page.goto('/settings');
  await page.getByRole('button', { name: 'Direct search', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Add groups', exact: true })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Remove alt.binaries.fixture', exact: true })).toHaveCount(0);
  await page.getByRole('button', { name: 'Check coverage for alt.binaries.fixture', exact: true }).click();
  await expect(page.getByText('12', { exact: true })).toBeVisible();
});

test('Headers counts skipped and newly failed positions as processed and qualifies completion', async ({ page }) => {
  await mockAPI(page);
  await page.clock.install();
  await page.route('**/api/v1/header-archive', (route) => route.fulfill({ json: {
    state: 'ready', availableBytes: 1000000, datasets: [],
  } }));
  await page.route('**/api/v1/providers', (route) => route.fulfill({ json: [
    { name: 'primary', host: 'news.example.net', connections: 4 },
  ] }));
  await page.route('**/api/v1/providers/primary/groups/coverage', (route) => route.fulfill({ json: {
    estimatedArticles: 15000, firstArticle: '1', lastArticle: '15000',
  } }));
  let complete = false;
  await page.route('**/api/v1/providers/primary/groups/archive?*', (route) => route.fulfill({ json: {
    state: complete ? 'complete' : 'running',
    targetPositions: 15000, scannedPositions: complete ? 6000 : 1000, reusedPositions: 5000,
    skippedFailedPositions: 3500, failedPositions: 500, fetchedHeaders: complete ? 6000 : 1000,
    storedBytes: 1000, elapsedMs: 10000, fetchElapsedMs: 10000,
  } }));
  await page.goto('/headers');
  const progress = page.getByRole('progressbar', { name: 'Archive progress for alt.binaries.mp3.abooks' });
  await expect(progress).toHaveAttribute('value', '10000');
  await expect(page.locator('dl > div').filter({ hasText: 'Estimated time left' })).toHaveText('Estimated time left<1 min');
  complete = true;
  await page.clock.runFor(2500);
  await expect(page.getByText('Archive run finished with failed ranges.')).toBeVisible();
  await expect(progress).toHaveAttribute('value', '15000');
  await expect(page.getByText('15,000 of 15,000 positions processed (100%)')).toBeVisible();
  await expect(page.locator('dl > div').filter({ hasText: 'Previously failed positions skipped' })).toContainText('3,500');
  await expect(page.locator('dl > div').filter({ hasText: 'Positions failed this run' })).toContainText('500');
});

test('Headers refreshes missed archive completions and blocks competing group starts', async ({ page }) => {
  await mockAPI(page);
  await page.clock.install();
  const first = 'alt.binaries.first';
  const other = 'alt.binaries.other';
  const dataset = (group: string, last: number) => ({
    provider: 'primary', group, chunkCount: 1, coveredPositions: last, storedBytes: last * 10,
    savedRanges: [{ first: '1', last: String(last) }],
  });
  let saved = 0;
  let inventoryReads = 0;
  let archive: components['schemas']['GroupArchiveStatus'] = {
    state: 'idle', targetPositions: 100, scannedPositions: 40, reusedPositions: 0,
    fetchedHeaders: 40, storedBytes: 400, elapsedMs: 500,
  };
  await page.route('**/api/v1/config', (route) => route.fulfill({ json: {
    fields: {
      'engines.directsearch.provider': { value: 'primary' },
      'engines.directsearch.groups': { value: [first, other] },
    },
  } }));
  await page.route('**/api/v1/providers', (route) => route.fulfill({ json: [
    { name: 'primary', host: 'news.example.net', connections: 4 },
  ] }));
  await page.route('**/api/v1/header-archive', (route) => {
    inventoryReads++;
    return route.fulfill({ json: {
      state: 'ready', availableBytes: 1000000,
      datasets: [dataset(other, 25), ...(saved ? [dataset(first, saved)] : [])],
    } });
  });
  await page.route('**/api/v1/providers/primary/groups/coverage', (route) => route.fulfill({ json: {
    estimatedArticles: 100, firstArticle: '1', lastArticle: '100',
  } }));
  await page.route('**/api/v1/providers/primary/groups/archive?*', (route) => {
    const group = new URL(route.request().url()).searchParams.get('group');
    return route.fulfill({ json: group === first ? archive : {
      ...archive, state: 'idle', failedRanges: [{ first: 30, last: 40, attempts: 1, lastError: 'Timed out', updatedAt: createdAt }],
    } });
  });
  await page.goto('/headers');
  const card = page.locator('.group-card').filter({ hasText: other });
  const fetchMissing = card.getByRole('button', { name: 'Fetch 75 missing positions' });
  await expect(fetchMissing).toBeEnabled();
  await card.getByLabel(`Archive tools for ${other}`, { exact: true }).click();
  const recent = card.getByRole('button', { name: `Archive recent for ${other}` });
  await expect(recent).toBeEnabled();
  await expect(page.getByText('0 of 100 positions saved', { exact: true })).toBeVisible();
  for (const [positions, startedAt] of [[40, '2026-12-10T10:00:00Z'], [70, '2026-12-10T10:01:00Z'], [100, '2026-12-10T10:01:30Z']] as const) {
    saved = positions;
    archive = { ...archive, state: 'complete', startedAt };
    await page.clock.runFor(5000);
    await expect(page.getByText(`${positions} of 100 positions saved`, { exact: true })).toBeVisible();
  }
  await expect(page.getByText('Archive up to date', { exact: true })).toBeVisible();
  expect(inventoryReads).toBe(4);
  archive = { ...archive, state: 'running', startedAt: '2026-12-10T10:02:00Z' };
  await page.clock.runFor(5000);
  await expect(page.getByRole('button', { name: `Cancel archive for ${first}` })).toBeEnabled();
  await expect(page.getByText(`Wait for the archive run for ${first} to finish before starting this group.`)).toBeVisible();
  await expect(fetchMissing).toBeDisabled();
  const actions = ['Archive recent', 'Continue older', 'Archive all', 'Retry failed ranges'];
  for (const action of actions) await expect(page.getByRole('button', { name: `${action} for ${other}` })).toBeDisabled();
  archive = { ...archive, state: 'cancelled' };
  await page.clock.runFor(1500);
  for (const action of actions) await expect(page.getByRole('button', { name: `${action} for ${other}` })).toBeEnabled();
});

test('Headers leads with missing positions and keeps manual range controls under tools', async ({ page }, testInfo) => {
  // The dense coverage grid renders ~10k cells; give the flow room.
  test.setTimeout(90000);
  await mockAPI(page);
  let cancelled = false;
  let backfillSaved = false;
  const firstArticle = 9007199254741000n;
  const lastArticle = firstArticle + 19999n;
  const savedRanges = [
    { first: String(firstArticle - 1000n), last: String(firstArticle + 3999n) },
    { first: String(firstArticle + 10000n), last: String(lastArticle + 4999n) },
  ];
  await page.route('**/api/v1/header-archive', (route) => route.fulfill({ json: {
    state: 'ready', totalBytes: 1000000000, availableBytes: 750000000,
    datasets: cancelled ? [{
      provider: 'primary', group: 'alt.binaries.mp3.abooks',
      chunkCount: backfillSaved ? 3 : 2, coveredPositions: backfillSaved ? 20001 : 20000, storedBytes: 96000,
      savedRanges: backfillSaved
        ? [savedRanges[0], { first: String(firstArticle + 4500n), last: String(firstArticle + 4500n) }, savedRanges[1]]
        : savedRanges,
    }] : [],
  } }));
  await page.route('**/api/v1/providers', (route) => route.fulfill({ json: [
    { name: 'primary', host: 'news.example.net', connections: 4 },
  ] }));
  const group = 'alt.binaries.mp3.abooks';
  let coverageRequests = 0;
  let reportDates = true;
  await page.route('**/api/v1/providers/primary/groups/coverage', (route) => {
    expect(route.request().postDataJSON()).toEqual({ group });
    coverageRequests++;
    return route.fulfill({ json: {
      estimatedArticles: 15000, firstArticle: String(firstArticle), lastArticle: String(lastArticle),
      ...(reportDates ? { oldestObservedAt: '2009-01-09T00:00:00Z', newestObservedAt: '2026-04-12T00:00:00Z' } : {}),
    } });
  });
  let timelineRequests = 0;
  await page.route('**/api/v1/providers/primary/groups/archive/dates?*', (route) => {
    const complete = ++timelineRequests >= 2;
    return route.fulfill({ json: {
      earliestObservedAt: complete ? '2013-01-01T00:00:00Z' : '2026-03-01T00:00:00Z',
      newestObservedAt: '2026-03-12T00:00:00Z',
      months: complete
        ? [{ month: '2013-01', headerCount: 2110 }, { month: '2026-03', headerCount: 1234 }]
        : [{ month: '2026-03', headerCount: 750 }],
      indexedChunks: complete ? 2 : 1, totalChunks: 2,
    } });
  });
  const base = { scannedPositions: 0, targetPositions: 0, fetchedHeaders: 0, reusedPositions: 0, storedBytes: 0, elapsedMs: 0, checkingSaved: false, fetchElapsedMs: 0 };
  let status: components['schemas']['GroupArchiveStatus'] = { ...base, state: 'idle' };
  const starts: unknown[] = [];
  let statusReads = 0;
  // Failed ranges are int64 JSON numbers, so keep spans wide: doubles lose
  // precision above 2^53 and the fixture bounds sit near that limit.
  const failedRanges = [
    { first: Number(firstArticle + 4000n), last: Number(firstArticle + 8000n), attempts: 3, lastError: 'NNTP timeout', updatedAt: createdAt },
    { first: Number(firstArticle + 14000n), last: Number(firstArticle + 16000n), attempts: 1, lastError: 'Connection reset', updatedAt: createdAt },
  ];
  await page.route('**/api/v1/providers/primary/groups/archive?*', (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (url.pathname !== '/api/v1/providers/primary/groups/archive') return route.fallback();
    expect(url.searchParams.get('group')).toBe(group);
    if (request.method() === 'POST') {
      const payload = request.postDataJSON();
      starts.push(payload);
      if (payload.retryFailed) {
        status = { ...base, state: 'running', phase: 'fetching', targetPositions: 6000, failedRanges };
        return route.fulfill({ status: 202, json: status });
      }
      status = payload.all
        ? { ...base, state: 'running', targetPositions: 150000000, reusedPositions: 10000, checkingSaved: true }
        : { ...base, state: 'running', targetPositions: 1000000, scannedPositions: 10000, fetchedHeaders: 1000, reusedPositions: 10000, elapsedMs: 22500, fetchElapsedMs: 12000,
            activeRanges: [
              { first: String(firstArticle + 15000n), last: String(firstArticle + 15999n), attempt: 3, lastError: 'TLS timeout', elapsedMs: 41200, worker: '1' },
              { first: String(firstArticle + 17000n), last: String(firstArticle + 17999n), attempt: 1, elapsedMs: 8300, worker: '2' },
            ], workers: 4, phase: 'fetching', deferredCount: 1, deferredPositions: 10000,
            workerStates: [
              { id: '1', stage: 'fetching', first: String(firstArticle + 15000n), last: String(firstArticle + 15999n), attempt: 3, lastError: 'TLS timeout', elapsedMs: 41200 },
              { id: '2', stage: 'fetching', first: String(firstArticle + 17000n), last: String(firstArticle + 17999n), attempt: 1, elapsedMs: 8300 },
              { id: '3', stage: 'waiting', elapsedMs: 150 },
              { id: '4', stage: 'connecting', elapsedMs: 40 },
            ],
            events: [
              { at: '2026-12-09T12:00:00Z', kind: 'started', first: String(firstArticle + 15000n), last: String(firstArticle + 15999n) },
              { at: '2026-12-09T12:00:04Z', kind: 'deferred', first: String(firstArticle + 15000n), last: String(firstArticle + 15999n), attempt: 2, error: 'TLS timeout', backoffMs: 4000 },
              { at: '2026-12-09T12:00:11Z', kind: 'deferred', first: String(firstArticle + 15000n), last: String(firstArticle + 15999n), attempt: 3, error: 'TLS timeout', backoffMs: 8000 },
              { at: '2026-12-09T12:00:13Z', kind: 'started', first: String(firstArticle + 17000n), last: String(firstArticle + 17999n) },
              { at: '2026-12-09T12:00:14Z', kind: 'completed', first: String(firstArticle + 12000n), last: String(firstArticle + 12999n), headers: 10000, bytes: 512000, durationMs: 41800 },
            ] };
      return route.fulfill({ status: 202, json: status });
    }
    if (request.method() === 'DELETE') {
      cancelled = true;
      const { activeRanges: _activeRanges, workers: _workers, workerStates: _workerStates, deferredCount: _deferredCount, deferredPositions: _deferredPositions, ...rest } = status;
      status = { ...rest, state: 'cancelled', elapsedMs: 62000, failedRanges };
    }
    if (request.method() === 'GET') {
      statusReads++;
      return route.fulfill({ json: status });
    }
    return route.fulfill({ json: status });
  });
  await page.setViewportSize({ width: 320, height: 844 });
  await page.goto('/');
  await page.getByRole('navigation', { name: 'Main navigation' }).getByRole('link', { name: 'Headers' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Headers' })).toBeVisible();
  const storage = page.getByRole('region', { name: 'Archive storage' });
  await expect(storage.getByText('Archive ready', { exact: true })).toBeVisible();
  await expect(storage.locator('dl > div').filter({ hasText: 'Mount state' })).toContainText('Mounted');
  await expect(storage.locator('dl > div').filter({ hasText: 'Free space' })).toContainText('750 MB');
  await expect(storage.locator('dl > div').filter({ hasText: 'Archive size' })).toContainText('0 B');
  await expect(storage.locator('dl > div').filter({ hasText: 'Groups with batches' })).toContainText('0');
  await expect(storage.getByRole('list', { name: 'Archived groups' })).toHaveCount(0);
  const retention = page.getByRole('region', { name: 'Article position coverage' });
  await expect(retention.getByText('0 of 20,000 positions saved')).toBeVisible();
  await expect(retention.getByText('Oldest position')).toContainText('2009-01-09');
  await expect(retention.getByText('Newest position')).toContainText('2026-04-12');
  await expect(retention.locator('.endpoints > span').first()).toContainText('Newest position');
  await expect.poll(() => statusReads).toBeGreaterThan(0);
  expect(coverageRequests).toBe(1);
  expect(timelineRequests).toBe(0);
  expect(starts).toEqual([]);
  await checkAccessibility(page);
  const tools = page.getByText('Archive tools', { exact: true });
  await expect(tools).toBeVisible();
  await expect(page.getByRole('region', { name: 'SQLite header index' })).toHaveCount(0);
  const recent = page.getByRole('button', { name: `Archive recent for ${group}`, exact: true });
  await expect(recent).toBeHidden();
  const confirmation = page.getByRole('dialog', { name: 'Archive all retained headers' });
  await page.getByRole('button', { name: 'Fetch 20,000 missing positions', exact: true }).click();
  await expect(confirmation).toContainText('20,000 positions are missing.');
  await confirmation.getByRole('button', { name: 'Cancel', exact: true }).click();
  expect(starts).toEqual([]);
  await tools.click();
  const continueOlder = page.getByRole('button', { name: `Continue older for ${group}`, exact: true });
  await expect(continueOlder).toBeDisabled();
  const positions = page.getByRole('combobox', { name: 'Article positions per run' });
  await expect(positions).toHaveValue('10000');
  await positions.selectOption('1000000');
  const speed = page.getByRole('combobox', { name: 'Fetch speed' });
  await expect(speed).toHaveValue('auto');
  await speed.selectOption('4');
  await page.getByRole('button', { name: `Archive recent for ${group}`, exact: true }).click();
  const chips = page.locator('.group-chips');
  await expect(chips.getByText('Running', { exact: true })).toBeVisible();
  await expect(page.locator('svg.throughput-graph')).toBeVisible({ timeout: 10000 });
  await expect(page.locator('svg.throughput-graph rect.throughput-bar').first()).toBeAttached();
  await expect(page.locator('svg.throughput-graph rect.throughput-bar')).not.toHaveCount(0);
  const archiveProgress = page.getByRole('progressbar', { name: `Archive progress for ${group}` });
  await expect(archiveProgress).toHaveAttribute('value', '20000');
  await expect(archiveProgress).toHaveCSS('accent-color', await themeColor(page, '--timeline'));
  await expect(page.getByText('20,000 of 1,000,000 positions processed (2%)', { exact: true })).toBeVisible();
  // The grid highlights every in-flight chunk while the run is active, and
  // the totals show the effective worker count.
  const coverageGrid = page.getByRole('region', { name: 'Article position coverage grid' });
  const gridSummary = coverageGrid.getByText('Coverage grid', { exact: true });
  const grid = coverageGrid.locator('.coverage-grid');
  const fetchingCells = grid.locator('.cell-fetching');
  await expect(gridSummary).toBeVisible();
  await expect(grid).toHaveCount(0);
  // The live activity feed shows the most recent chunk events, and a
  // deferred-then-retried range reports its upcoming attempt and backoff.
  const activity = page.getByRole('list', { name: `Archive activity for ${group}` });
  await expect(activity).toBeVisible();
  await expect(page.getByText('Fetching batches', { exact: true })).toBeVisible();
  await expect(activity.locator('li')).toHaveCount(5);
  await expect(activity).toContainText('retry 3 in 8 s · TLS timeout');
  await expect(activity).toContainText('10,000 headers in 41.8 s');
  // The per-worker strip names each session's stage, its chunk, and the
  // deferred-retry detail on the worker refetching a parked batch.
  const workerStrip = page.getByRole('list', { name: `Fetch workers for ${group}` });
  await expect(workerStrip).toBeVisible();
  await expect(workerStrip.locator('li')).toHaveCount(4);
  await expect(workerStrip).toContainText('worker 1 · fetching');
  await expect(workerStrip).toContainText(`${firstArticle + 15000n}–${firstArticle + 15999n}`);
  await expect(workerStrip).toContainText('attempt 3');
  await expect(workerStrip).toContainText('TLS timeout');
  await expect(workerStrip).toContainText('worker 2 · fetching');
  await expect(workerStrip).toContainText('worker 3 · waiting for a batch');
  await expect(workerStrip).toContainText('worker 4 · connecting');
  await expect(page.locator('dl > div').filter({ hasText: 'Fetch workers' })).toContainText('4');
  await expect(page.locator('dl > div').filter({ hasText: 'Batches deferred' })).toContainText('1');
  expect(starts).toEqual([{ positions: 1000000, workers: 4 }]);
  await expect(page.getByText('22.5 s', { exact: true })).toBeVisible();
  const rate = page.locator('dl > div').filter({ has: page.getByText('Average headers/min', { exact: true }) });
  const estimate = page.locator('dl > div').filter({ hasText: 'Estimated time left' });
  await expect(rate).toHaveText('Average headers/min5,000');
  await expect(estimate).toHaveText('Estimated time left20 min');
  await expect(estimate).toBeVisible();
  await gridSummary.click();
  await expect(fetchingCells).not.toHaveCount(0);
  expect(await fetchingCells.count()).toBeLessThan(2000);
  await fetchingCells.first().hover();
  const gridDetail = page.getByRole('region', { name: 'Article position coverage grid' }).locator('.grid-detail');
  await expect(gridDetail).toContainText('attempt 3');
  await expect(gridDetail).toContainText('last error: TLS timeout');
  await page.screenshot({ path: testInfo.outputPath('headers-active-archive.png'), fullPage: true, animations: 'disabled' });
  await page.getByRole('button', { name: `Cancel archive for ${group}`, exact: true }).click();
  await expect(page.getByText('Archive run cancelled. Completed batches remain available.')).toBeVisible();
  await expect(page.getByText('1m 02s', { exact: true })).toBeVisible();
  await expect(estimate).toHaveCount(0);
  await expect(chips.getByText('Running', { exact: true })).toHaveCount(0);
  await expect(fetchingCells).toHaveCount(0);
  await expect(workerStrip).toHaveCount(0);
  const stats = page.getByLabel(`Archive and index statistics for ${group}`);
  await expect(stats.locator('div').filter({ hasText: 'Saved positions' }).locator('dd')).toHaveText('20,000');
  await expect(chips.getByText('70% of retention', { exact: true })).toBeVisible();
  await expect(chips.getByText('2 failed ranges', { exact: true })).toBeVisible();
  const failedStrip = page.locator('.failed-strip');
  await expect(failedStrip.getByText('2 ranges failed to archive and will be skipped by regular runs.', { exact: true })).toBeVisible();
  await expect(failedStrip.getByText(/Positions [\d,]+–[\d,]+/)).toBeVisible();
  await expect(failedStrip.getByText(/last error: Connection reset/)).toBeVisible();
  const gridCells = coverageGrid.locator('.cell');
  expect(await gridCells.count()).toBeGreaterThan(5000);
  expect(await coverageGrid.locator('.cell-saved').count()).toBeGreaterThan(1000);
  const failedCell = coverageGrid.locator('.cell-failed').first();
  await expect(failedCell).toBeVisible();
  await failedCell.hover();
  await expect(coverageGrid.locator('.grid-detail')).toContainText('Failed');
  await expect(coverageGrid.locator('.grid-detail')).toContainText('last error:');
  await page.mouse.move(0, 0);
  await grid.focus();
  const firstCell = Number(await grid.locator('.cell-active').getAttribute('data-cell'));
  const columns = await grid.evaluate((element) => getComputedStyle(element).gridTemplateColumns.split(' ').length);
  await page.keyboard.press('ArrowDown');
  await expect(grid.locator('.cell-active')).toHaveAttribute('data-cell', String(firstCell + columns));
  await expect(coverageGrid.locator('.grid-detail')).toContainText('Positions');
  const retryFailed = page.getByRole('button', { name: `Retry failed ranges for ${group}`, exact: true });
  await expect(retryFailed).toBeEnabled();
  await retryFailed.click();
  await expect.poll(() => starts.at(-1)).toEqual({ retryFailed: true, workers: 4 });
  await expect(chips.getByText('Running', { exact: true })).toBeVisible();
  await expect(retryFailed).toBeDisabled();
  await expect(failedStrip).toBeVisible();
  await expect(coverageGrid.locator('.cell-failed').first()).toBeVisible();
  await page.getByRole('button', { name: `Cancel archive for ${group}`, exact: true }).click();
  await expect(chips.getByText('2 failed ranges', { exact: true })).toBeVisible();
  await expect(retryFailed).toBeEnabled();
  await retryFailed.click();
  await expect.poll(() => starts).toHaveLength(3);
  status = { ...base, state: 'complete', scannedPositions: 6000, targetPositions: 6000, fetchedHeaders: 6000 };
  await expect(failedStrip).toHaveCount(0);
  await expect(chips.getByText('2 failed ranges', { exact: true })).toHaveCount(0);
  await expect(coverageGrid.locator('.cell-failed')).toHaveCount(0);
  await expect(coverageGrid.locator('.cell-saved').first()).toBeVisible();
  await expect(storage.getByText('96 kB', { exact: true }).first()).toBeVisible();
  await expect(retention.getByText('14,000 of 20,000 positions saved')).toBeVisible();
  await expect(retention.getByText('(70%)', { exact: true })).toBeVisible();
  await expect(retention.getByText('6,000 unsaved across 1 gap')).toBeVisible();
  expect(await retention.locator('canvas').evaluate((canvas: HTMLCanvasElement) => {
    const context = canvas.getContext('2d')!;
    return [0.1, 0.35, 0.75, 0.9].map((position) => context.getImageData(Math.floor(canvas.width * position), 1, 1, 1).data[3]);
  })).toEqual([255, 255, 0, 255]);
  expect(timelineRequests).toBe(0);
  await expect(page.getByRole('button', { name: `Run sample for ${group}`, exact: true })).toBeVisible();
  expect(timelineRequests).toBe(0);
  await tools.click();
  const dates = page.getByRole('region', { name: 'Saved header dates' });
  await dates.getByRole('button', { name: 'Load monthly counts', exact: true }).press('Enter');
  const month = dates.getByRole('cell', { name: 'January 2013, 2,110 saved headers' });
  await expect(month).toBeVisible();
  const yearLabels = dates.locator('.year-label');
  const savedMonths = dates.locator('.calendar-month.saved');
  await expect(yearLabels).toHaveCount(18);
  await expect(yearLabels.first()).toHaveText('2026');
  await expect(yearLabels.last()).toHaveText('2009');
  await expect(yearLabels.nth(1)).toHaveText('');
  await expect(savedMonths).toHaveCount(2);
  await expect(dates.locator('.calendar-year').nth(13).locator('.calendar-month.saved')).toHaveAttribute('title', 'January 2013, 2,110 saved headers');
  expect(timelineRequests).toBe(2);

  await page.setViewportSize({ width: 1440, height: 960 });
  await expect(yearLabels).toHaveText(Array.from({ length: 18 }, (_, index) => String(2026 - index)));
  await dates.screenshot({ path: testInfo.outputPath('headers-saved-calendar.png'), animations: 'disabled' });
  await dates.getByRole('button', { name: 'Hide monthly counts', exact: true }).click();
  await expect(month).toBeHidden();
  await page.setViewportSize({ width: 320, height: 844 });
  await tools.click();
  await positions.selectOption('100000');
  await expect(continueOlder).toBeEnabled();
  await continueOlder.click();
  await expect.poll(() => starts.slice(3)).toEqual([{ positions: 100000, workers: 4, older: true }]);
  await page.getByRole('button', { name: `Cancel archive for ${group}`, exact: true }).click();
  const archiveAll = page.getByRole('button', { name: 'Fetch 6,000 missing positions', exact: true });
  await archiveAll.click();
  await expect(confirmation).toContainText('oldest available position to the newest');
  await confirmation.getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(confirmation).not.toBeVisible();
  expect(starts).toHaveLength(4);
  await archiveAll.click();
  await confirmation.getByRole('button', { name: 'Start full archive' }).click();
  await expect(page.getByText('Checking saved batches…')).toBeVisible();
  await expect(rate).toHaveCount(0);
  await expect(estimate).toHaveCount(0);
  await expect(page.getByRole('progressbar', { name: `Archive progress for ${group}` })).toHaveAttribute('max', '150000000');
  expect(starts.slice(3)).toEqual([{ positions: 100000, workers: 4, older: true }, { all: true, workers: 4 }]);
  await expect(positions).toHaveCount(0);
  backfillSaved = true;
  status = { ...status, scannedPositions: 1, checkingSaved: false };
  // Advance the refresh throttle while keeping the archive running.
  await page.clock.setSystemTime(Date.now() + 15000);
  await expect(retention.getByText('14,001 of 20,000 positions saved')).toBeVisible();
  await expect(page.getByText('Archiving headers…')).toBeVisible();
  expect(await retention.locator('canvas').evaluate((canvas: HTMLCanvasElement) => {
    return canvas.getContext('2d')!.getImageData(Math.floor(canvas.width * 0.775), 1, 1, 1).data[3];
  })).toBeGreaterThan(200);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  reportDates = false;
  await page.getByRole('button', { name: `Refresh coverage for ${group}`, exact: true }).click();
  await expect(retention.getByText('2026-04-12')).toHaveCount(0);
  await expect(retention.getByText('14,001 of 20,000 positions saved')).toBeVisible();
});

test('Headers applies fetch speed changes during an archive run', async ({ page }) => {
  await mockAPI(page);
  const group = 'alt.binaries.mp3.abooks';
  await page.route('**/api/v1/header-archive', (route) => route.fulfill({ json: {
    state: 'ready', totalBytes: 100, availableBytes: 0, datasets: [{
      provider: 'primary', group, sizeBytes: 100, chunkCount: 1, positions: 19891,
      savedRanges: [{ first: '100', last: '19990' }],
    }],
  } }));
  await page.route('**/api/v1/providers', (route) => route.fulfill({ json: [
    { name: 'primary', host: 'news.example.net', connections: 8 },
  ] }));
  await page.route('**/api/v1/providers/primary/groups/coverage', (route) => route.fulfill({ json: {
    estimatedArticles: 10000, firstArticle: '100', lastArticle: '20000',
  } }));
  const base = { scannedPositions: 0, targetPositions: 100000, fetchedHeaders: 500, reusedPositions: 0, storedBytes: 1000, elapsedMs: 5000, fetchElapsedMs: 4000 };
  let status: components['schemas']['GroupArchiveStatus'] = { ...base, state: 'idle' };
  const speedChanges: unknown[] = [];
  await page.route('**/api/v1/providers/primary/groups/archive?*', (route) => {
    const url = new URL(route.request().url());
    // Leave /archive/speed to its own route.
    if (url.pathname !== '/api/v1/providers/primary/groups/archive') return route.fallback();
    if (route.request().method() === 'POST') {
      const payload = route.request().postDataJSON() as Record<string, unknown>;
      expect(payload).toEqual({ catchUp: true, auto: true });
      status = { ...base, state: 'running', speed: payload.auto ? 'auto' : String(payload.workers), workers: payload.auto ? 3 : Number(payload.workers), activeRanges: [{ first: '15000', last: '15999' }] };
      return route.fulfill({ status: 202, json: status });
    }
    return route.fulfill({ json: status });
  });
  // Registered last so it wins over the broader archive?* glob above.
  await page.route('**/api/v1/providers/primary/groups/archive/speed?*', (route) => {
    const payload = route.request().postDataJSON() as Record<string, unknown>;
    speedChanges.push(payload);
    status = { ...status, speed: payload.auto ? 'auto' : String(payload.workers), workers: payload.auto ? 3 : Number(payload.workers) };
    return route.fulfill({ json: status });
  });
  await page.goto('/');
  await page.getByRole('navigation', { name: 'Main navigation' }).getByRole('link', { name: 'Headers' }).click();
  const speed = page.getByRole('combobox', { name: 'Fetch speed' });
  await expect(speed).toBeHidden();
  await page.getByRole('button', { name: 'Fetch 10 missing positions', exact: true }).click();
  // The selector stays enabled while the run is active.
  await expect(speed).toBeEnabled();
  await expect(speed).toHaveValue('auto');
  await speed.selectOption('6');
  await expect.poll(() => speedChanges).toEqual([{ workers: 6 }]);
  // The selector and totals reflect the server-confirmed mode.
  await expect(speed).toHaveValue('6');
  await expect(page.locator('dl > div').filter({ hasText: 'Fetch workers' })).toContainText('6');
  await speed.selectOption('auto');
  await expect.poll(() => speedChanges).toEqual([{ workers: 6 }, { auto: true }]);
  await expect(speed).toHaveValue('auto');
  await expect(page.locator('dl > div').filter({ hasText: 'Fetch workers' })).toContainText('3');
});

test('Headers imports saved batches and searches individual indexed articles without a date', async ({ page }) => {
  await mockAPI(page);
  await page.route('**/api/v1/header-archive', (route) => route.fulfill({ json: { state: 'ready', datasets: [] } }));
  await page.route('**/api/v1/providers', (route) => route.fulfill({ json: [
    { name: 'primary', host: 'news.example.net', connections: 4 },
  ] }));
  let started = false;
  await page.route('**/api/v1/providers/primary/groups/index?*', (route) => {
    if (route.request().method() === 'POST') {
      started = true;
      return route.fulfill({ status: 202, json: { state: 'running', indexedHeaders: 0, indexedBatches: 0, databaseBytes: 0, walBytes: 0, elapsedMs: 0 } });
    }
    return route.fulfill({ json: {
      state: started ? 'complete' : 'idle', indexedHeaders: started ? 1000000 : 0,
      indexedBatches: started ? 100 : 0, databaseBytes: started ? 140000000 : 0, walBytes: 0, elapsedMs: started ? 6200 : 0,
    } });
  });
  await page.route('**/api/v1/providers/primary/groups/index/search?*', (route) => {
    const query = new URL(route.request().url()).searchParams;
    expect(query.get('group')).toBe('alt.binaries.mp3.abooks');
    expect(query.get('q')).toBe('demo-token');
    expect(query.has('date')).toBe(false);
    return route.fulfill({ json: {
      matches: [
        { number: '126001', subject: 'demo-token one', postedAt: '2026-12-01T00:00:00Z', poster: 'Reader' },
        { number: '126002', subject: 'demo-token two', postedAt: '2026-12-02T00:00:00Z', poster: 'Other Reader' },
      ],
      hasMore: false, durationMs: 23,
    } });
  });
  await page.setViewportSize({ width: 320, height: 844 });
  await page.goto('/headers');
  await page.getByText('Archive tools', { exact: true }).click();
  const index = page.getByRole('region', { name: 'SQLite header index' });
  await index.getByRole('button', { name: 'Import saved headers', exact: true }).press('Enter');
  const stats = page.getByLabel('Archive and index statistics for alt.binaries.mp3.abooks');
  await expect(stats.getByText('1,000,000', { exact: true })).toBeVisible();
  await expect(stats.getByText('140 MB', { exact: true })).toBeVisible();
  await index.getByRole('searchbox', { name: 'Search saved subjects' }).fill('demo-token');
  await index.getByRole('button', { name: 'Search index', exact: true }).press('Enter');
  await expect(index.getByRole('list', { name: 'Matching articles' }).getByRole('listitem')).toHaveCount(2);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
});

test('Headers offers a legacy rebuild and keeps preview search enabled', async ({ page }) => {
  await mockAPI(page);
  await page.clock.install();
  await page.route('**/api/v1/header-archive', (route) => route.fulfill({ json: { state: 'ready', datasets: [] } }));
  await page.route('**/api/v1/providers', (route) => route.fulfill({ json: [
    { name: 'primary', host: 'news.example.net', connections: 4 },
  ] }));
  const totals = { indexedHeaders: 1000000, indexedBatches: 100, databaseBytes: 140000000, walBytes: 0, elapsedMs: 6200 };
  let rebuild = false;
  let searched = false;
  let indexReads = 0;
  let releaseStatus = () => {};
  const statusReady = new Promise<void>((resolve) => { releaseStatus = resolve; });
  await page.route('**/api/v1/providers/primary/groups/index?*', async (route) => {
    if (!rebuild) {
      if (++indexReads === 2) await statusReady;
      return route.fulfill({ json: { ...totals, state: 'idle', formatVersion: 1 } });
    }
    if (!searched) {
      return route.fulfill({ json: { ...totals, state: 'running', operation: 'rebuild', rebuildBatches: 40, rebuildTotalBatches: 100 } });
    }
    return route.fulfill({ json: { ...totals, state: 'complete', operation: 'rebuild', formatVersion: 2, databaseBytes: 80000000 } });
  });
  await page.route('**/api/v1/providers/primary/groups/index/rebuild?*', (route) => {
    expect(route.request().method()).toBe('POST');
    expect(new URL(route.request().url()).searchParams.get('group')).toBe('alt.binaries.mp3.abooks');
    rebuild = true;
    return route.fulfill({ status: 202, json: { ...totals, state: 'running', operation: 'rebuild', rebuildBatches: 40, rebuildTotalBatches: 100 } });
  });
  await page.route('**/api/v1/providers/primary/groups/index/search?*', (route) => {
    searched = true;
    return route.fulfill({ json: { matches: [], hasMore: false, durationMs: 1 } });
  });
  await page.setViewportSize({ width: 320, height: 844 });
  await page.goto('/headers');
  await page.getByText('Archive tools', { exact: true }).click();
  const index = page.getByRole('region', { name: 'SQLite header index' });
  await expect(index.getByText('Original', { exact: true })).toBeVisible();
  const rebuildButton = index.getByRole('button', { name: 'Rebuild compact index' });
  await expect(rebuildButton).toBeEnabled();
  try {
    await page.clock.runFor(5000);
    await expect.poll(() => indexReads).toBe(2);
    await expect(rebuildButton).toBeDisabled();
    await expect(index.getByRole('button', { name: 'Import saved headers' })).toBeDisabled();
  } finally {
    releaseStatus();
  }
  await rebuildButton.click();
  await expect(index.getByText('40 of 100 batches verified', { exact: false })).toBeVisible();
  await expect(index.getByRole('button', { name: 'Import saved headers' })).toBeDisabled();
  await index.getByRole('searchbox', { name: 'Search saved subjects' }).fill('demo-token');
  await index.getByRole('button', { name: 'Search index', exact: true }).click();
  await page.clock.runFor(1000);
  await expect(index.getByText('Compact index ready', { exact: false })).toBeVisible();
  await expect(page.getByLabel('Archive and index statistics for alt.binaries.mp3.abooks').getByText('80 MB', { exact: true })).toBeVisible();
  await expect(index.getByRole('button', { name: 'Rebuild compact index' })).toHaveCount(0);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
});

test('Headers navigation shows accessible progress for an active archive', async ({ page }) => {
  await mockAPI(page);
  await page.clock.install();
  await page.setViewportSize({ width: 320, height: 844 });
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  let progress: { processedPositions: number; targetPositions: number } | undefined;
  let running = true;
  let activityRequests = 0;
  await page.route('**/api/v1/header-archive/activity', (route) => {
    activityRequests++;
    if (activityRequests === 1) return route.fulfill({ status: 503, json: {} });
    return route.fulfill({ json: { enabled: true, running, progress } });
  });
  const firstStatus = page.waitForResponse((response) =>
    response.url().endsWith('/api/v1/header-archive/activity') && response.status() === 503);
  await page.goto('/history');
  await firstStatus;
  const tab = page.getByRole('link', { name: 'Headers', exact: true });
  await expect(tab).not.toHaveAttribute('aria-describedby');
  await page.clock.runFor(6000);
  await expect(tab).toHaveAccessibleDescription('Archiving headers');
  const spinner = tab.getByTitle('Archiving headers');
  await expect(spinner).toBeVisible();
  const spinnerAnimation = () => spinner.evaluate((element) => getComputedStyle(element, '::before').animationName);
  expect(await spinnerAnimation()).not.toBe('none');
  await page.emulateMedia({ reducedMotion: 'reduce' });
  expect(await spinnerAnimation()).toBe('none');

  progress = { processedPositions: 23, targetPositions: 50 };
  await page.clock.runFor(5000);
  await expect(tab).toHaveAccessibleDescription('Archiving headers, 46% of positions processed');
  await expect(tab.getByText('46%', { exact: true })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  expect(await tab.evaluate((link) => link.scrollWidth)).toBe(await tab.evaluate((link) => link.clientWidth));

  running = false;
  progress = undefined;
  await page.clock.runFor(5000);
  await expect(tab.getByText('46%', { exact: true })).toHaveCount(0);
  await expect(tab).not.toHaveAttribute('aria-describedby');
});

test('Headers links to the settings section needed for setup', async ({ page }) => {
  await mockAPI(page);
  await page.route('**/api/v1/config', (route) => route.fulfill({ json: {
    fields: { 'engines.directsearch.groups': { value: [] } },
  } }));
  let providers = [{ name: 'primary', host: 'news.example.net', connections: 2 }];
  await page.route('**/api/v1/providers', (route) => route.fulfill({ json: providers }));
  await page.goto('/headers');
  await expect(page.getByText('Add a newsgroup', { exact: false })).toBeVisible();
  const settings = page.getByRole('link', { name: 'Open Settings', exact: true });
  await expect(settings).toHaveAttribute('href', '/settings?section=directsearch');
  providers = [];
  await page.reload();
  await expect(settings).toHaveAttribute('href', '/settings?section=connections');
});

test('Navigation stays clear of the wordmark and theme button on tablets', async ({ page }) => {
  await mockAPI(page);
  await page.route('**/api/v1/header-archive/activity', (route) => route.fulfill({ json: {
    enabled: true, running: true, progress: { processedPositions: 23, targetPositions: 50 },
  } }));
  await page.goto('/search');
  await expect(page.getByText('46%', { exact: true })).toBeVisible();
  for (const width of [640, 799, 800, 959, 960]) {
    await page.setViewportSize({ width, height: 900 });
    const overlaps = await page.locator('.app-bar').evaluate((bar) => {
      const nav = bar.querySelector('nav')!.getBoundingClientRect();
      const labels = bar.querySelectorAll('.brand-copy, .theme-toggle');
      return [...labels].some((label) => {
        const rect = label.getBoundingClientRect();
        return rect.left < nav.right && rect.right > nav.left && rect.top < nav.bottom && rect.bottom > nav.top;
      });
    });
    expect(overlaps, `navigation at ${width}px`).toBe(false);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
  }
});

test('Search uses a single configured Direct search group without exposing an editor', async ({ page }, testInfo) => {
  const { searches } = await mockAPI(page);
  await page.route('**/api/v1/engines', (route) => route.fulfill({ json: [
    { name: 'nzbindex', enabled: true, order: 1 },
    { name: 'directsearch', enabled: true, order: 2 },
  ] }));
  await page.setViewportSize({ width: 320, height: 844 });
  await page.goto('/search');
  await page.getByText('Search engine options', { exact: false }).click();
  const groupField = page.getByRole('group', { name: 'Search groups', exact: true });
  await expect(groupField.getByText('alt.binaries.mp3.abooks', { exact: true })).toBeVisible();
  await expect(groupField.getByRole('textbox')).toHaveCount(0);
  await expect(groupField.getByRole('checkbox')).toHaveCount(0);
  await expect(page.locator('input[type=date]')).toHaveCount(0);
  await expect(page.getByRole('checkbox', { name: 'Direct search', exact: true })).toBeDisabled();
  await page.screenshot({ path: testInfo.outputPath('search-engine-options.png'), fullPage: true, animations: 'disabled' });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  await checkAccessibility(page);
  await page.getByLabel('Header', { exact: true }).fill('EXAMPLE POST');
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`/jobs/${jobId}$`));
  expect(searches).toEqual([expect.objectContaining({ groups: [] })]);
  expect(searches[0]).not.toHaveProperty('date');
});

test('Search keeps at least one configured group and submits choices in priority order', async ({ page }) => {
  const { searches } = await mockAPI(page);
  const configured = ['alt.binaries.z', 'alt.binaries.a', 'alt.binaries.misc'];
  await page.route('**/api/v1/config', (route) => route.fulfill({ json: {
    fields: { 'engines.directsearch.groups': { value: configured } },
  } }));
  await page.setViewportSize({ width: 320, height: 844 });
  await page.goto('/search');
  await page.getByText('Search engine options', { exact: false }).click();
  const groups = page.getByRole('group', { name: 'Search groups', exact: true });
  const choice = (name: string) => groups.getByRole('checkbox', { name, exact: true });
  for (const name of configured) await expect(choice(name)).toBeChecked();
  await choice(configured[0]).uncheck();
  await choice(configured[1]).uncheck();
  await expect(choice(configured[2])).toBeDisabled();
  await expect(groups.getByText('1 of 3 selected.', { exact: false })).toBeVisible();

  await choice(configured[0]).check();
  await expect(choice(configured[2])).toBeEnabled();
  await expect(groups.getByText('2 of 3 selected.', { exact: false })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  await checkAccessibility(page);
  await page.getByLabel('Header', { exact: true }).fill('EXAMPLE POST');
  expect(new URL(page.url()).searchParams.getAll('group')).toEqual([configured[0], configured[2]]);
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`/jobs/${jobId}$`));
  expect(searches).toEqual([expect.objectContaining({ groups: [configured[0], configured[2]] })]);
});

test('Search points to Settings when no Direct search group is configured', async ({ page }) => {
  await mockAPI(page);
  await page.route('**/api/v1/config', (route) => route.fulfill({ json: {
    fields: { 'engines.directsearch.groups': { value: [] } },
  } }));
  await page.goto('/search');
  await page.getByText('Search engine options', { exact: false }).click();
  const groups = page.getByRole('group', { name: 'Search groups', exact: true });
  await expect(groups.getByRole('link', { name: 'Settings' })).toHaveAttribute('href', '/settings');
  await expect(groups.getByRole('checkbox')).toHaveCount(0);
  await expect(page.getByRole('checkbox', { name: 'Limit indexers to search groups' })).toBeDisabled();
  await expect(groups.getByRole('textbox')).toHaveCount(0);
});

test('Search preserves linked and saved group overrides until you return to Settings defaults', async ({ page }) => {
  const { searches } = await mockAPI(page);
  const linked = ['alt.binaries.older', 'alt.binaries.another'];
  const savedJob: Job = { ...job, query: { ...job.query, groups: linked } };
  await page.route(`**/api/v1/jobs/${jobId}`, (route) => route.fulfill({ json: savedJob }));
  const link = `nzblnk:?h=EXAMPLE123&g=${linked[0]}&g=${linked[1]}`;
  await page.goto(`/nzblnk?auto=0&link=${encodeURIComponent(link)}`);
  await page.getByText('Search engine options', { exact: false }).click();
  const groups = page.getByRole('group', { name: 'Search groups', exact: true });
  const imported = groups.getByRole('list', { name: 'Groups from this search' });
  await expect(imported.getByRole('listitem')).toHaveText(linked);
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`/jobs/${jobId}$`));
  expect(searches).toEqual([expect.objectContaining({ groups: linked })]);

  await page.goto(`/jobs/${jobId}`);
  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  await page.getByText('Search engine options', { exact: false }).click();
  await expect(imported.getByRole('listitem')).toHaveText(linked);
  await groups.getByRole('button', { name: 'Use configured groups' }).click();
  await expect(groups.getByText('alt.binaries.mp3.abooks', { exact: true })).toBeVisible();
  await expect(imported).toHaveCount(0);
  await expect(page).not.toHaveURL(/group=/);
});

test('Search keeps a strict group limit in edited and repeated searches', async ({ page }) => {
  const { searches } = await mockAPI(page);
  const group = 'alt.binaries.mp3.abooks';
  const limitedJob: Job = { ...job, query: { ...job.query, groups: [group], limitGroups: true } };
  await page.route(`**/api/v1/jobs/${jobId}`, (route) => route.fulfill({ json: limitedJob }));
  await page.route(`**/api/v1/jobs/${jobId}/events`, (route) => route.fulfill({
    contentType: 'text/event-stream', body: `event: snapshot\ndata: ${JSON.stringify(limitedJob)}\n\n`,
  }));
  await page.route(/\/api\/v1\/history(?:\?|$)/, (route) => route.fulfill({
    json: { items: [{ job: limitedJob, sends: [] }] },
  }));

  await page.goto('/search');
  await page.getByText('Search engine options', { exact: false }).click();
  const limit = page.getByRole('checkbox', { name: 'Limit indexers to search groups' });
  await expect(limit).not.toBeChecked();
  await expect(limit).toHaveAccessibleDescription(/NZBIndex and BinSearch.*Easynews and NZBKing are skipped/);
  await limit.check();
  await expect(page).toHaveURL(/limit_groups=1/);
  await page.getByLabel('Header', { exact: true }).fill('EXAMPLE123');
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.getByText(`Limited to ${group}`)).toBeVisible();
  expect(searches).toEqual([expect.objectContaining({ limitGroups: true, groups: [] })]);

  await page.goto(`/jobs/${jobId}`);
  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  await page.getByText('Search engine options', { exact: false }).click();
  await expect(limit).toBeChecked();
  await expect(page).toHaveURL(/limit_groups=1/);

  const repeated = { ...limitedJob, id: jobId + '-repeat' };
  let attempts = 0;
  await page.route(`**/api/v1/jobs/${jobId}/repeat`, (route) => {
    expect(route.request().method()).toBe('POST');
    expect(route.request().postData()).toBeNull();
    if (++attempts === 1) return route.fulfill({ status: 503, json: { error: { message: 'Could not start the repeat.' } } });
    return route.fulfill({ status: 201, json: repeated });
  });
  await page.route(`**/api/v1/jobs/${repeated.id}`, (route) => route.fulfill({ json: repeated }));
  await page.goto('/history');
  const repeat = page.getByRole('button', { name: 'Search again', exact: true });
  await repeat.click();
  await expect(page.getByRole('alert')).toHaveText('Could not start the repeat.');
  await repeat.click();
  await expect(page).toHaveURL(new RegExp(`/jobs/${repeated.id}$`));
  await expect(page.getByText(`Limited to ${group}`)).toBeVisible();
  await page.goto('/search?header=EXAMPLE123&limit_groups=0&limit_groups=1');
  await expect(page.getByText('Set limit_groups to 0 or 1.')).toBeVisible();
  expect(searches).toHaveLength(1);
});

for (const date of ['2026-12-08', undefined]) {
  test(`Direct search displays ${date ? 'live scan progress' : 'indexed header scope'}`, async ({ page }) => {
    await mockAPI(page);
    const directJob: Job = {
      ...job, query: { ...job.query, date }, status: 'running', results: [],
      engines: { directsearch: { status: 'searching', count: 0, durationMs: 0 } },
    };
    await page.route(`**/api/v1/jobs/${jobId}`, (route) => route.fulfill({ json: directJob }));
    await page.route(`**/api/v1/jobs/${jobId}/events`, (route) => route.fulfill({
      contentType: 'text/event-stream', body: [
        `event: snapshot\ndata: ${JSON.stringify(directJob)}\n\n`,
        `event: progress\ndata: ${JSON.stringify({ engine: 'directsearch', scanned: date ? 861000 : 0, total: 2100000 })}\n\n`,
      ].join(''),
    }));
    await page.goto(`/jobs/${jobId}`);
    const lane = page.getByRole('button', {
      name: date ? /Direct search.*Scanning 41% of .*positions/ : /Direct search.*Searching local headers.*2.1M in scope/,
    });
    await expect(lane).toBeVisible();
    if (date) {
      await expect(lane.locator('.lane-fill')).toHaveCSS('--fill', '41%');
    } else {
      await expect(lane.locator('.local-spinner')).toHaveCSS('animation-name', /spin$/);
      await page.emulateMedia({ reducedMotion: 'reduce' });
      await expect(lane.locator('.local-spinner')).toHaveCSS('animation-name', 'none');
    }
  });
}

test('local Direct search shows four worker pointers, committed header counts and elapsed time', async ({ page }, testInfo) => {
  await mockAPI(page);
  const running: Job = {
    ...job, query: { ...job.query, date: undefined }, status: 'running', results: [], hit: undefined,
    engines: { directsearch: { status: 'searching', count: 0, durationMs: 0 } },
  };
  const workers = [0, 5_000_000, 6_000_000, 9_000_000].map((scanned, worker) => {
    const first = 9007199254740993n + 40_000_000n * BigInt(worker);
    return { first: String(first), last: String(first + 39_999_999n), total: worker === 3 ? 37_612_359 : 37_612_360, scanned };
  });
  await page.route(`**/api/v1/jobs/${jobId}`, (route) => route.fulfill({ json: running }));
  await page.route(`**/api/v1/jobs/${jobId}/events`, (route) => route.fulfill({
    contentType: 'text/event-stream', body: [
      `event: snapshot\ndata: ${JSON.stringify(running)}\n\n`,
      `event: progress\ndata: ${JSON.stringify({
        engine: 'directsearch', scanned: 20_000_000, total: 150_449_439, archive: { group: 'alt.binaries.fixture', workers },
      })}\n\n`,
    ].join(''),
  }));
  await page.goto(`/jobs/${jobId}`);
  const lane = page.getByRole('button', { name: /Direct search.*20\.0M of 150\.4M headers.*13%.*\d+\.\d s/ });
  await expect(lane).toBeVisible();
  await expect(lane.locator('.lane-status')).toHaveAttribute('title', '20,000,000 of 150,449,439 headers searched');
  await expect(lane.locator('.archive-progress')).toHaveCSS('font-variant-numeric', 'tabular-nums');
  await expect(lane.locator('.archive-reserve')).toHaveText('150.4M');
  const ring = lane.locator('.progress-ring');
  await expect(ring).toHaveText('13%');
  await expect(ring).toHaveCSS('--progress-ring-value', '13%');
  await expect(page.locator('.lane-axis')).toHaveCount(0);
  const spans = lane.locator('.worker-span');
  await expect(spans).toHaveCount(4);
  await expect(spans.first()).toHaveAttribute('title', /Worker 1.*9,007,199,254,740,993.*0 of 37,612,360 headers/);
  for (const [i, worker] of workers.entries()) {
    await expect(spans.nth(i).locator('.worker-pointer')).toHaveCSS('--worker-progress', `${Math.floor(100 * worker.scanned / worker.total)}%`);
  }
  await page.screenshot({ path: testInfo.outputPath('parallel-direct-search.png'), animations: 'disabled' });
});

test('a completed Direct search keeps the worker bar and the article marker', async ({ page }, testInfo) => {
  await mockAPI(page);
  const running: Job = {
    ...job, query: { ...job.query, date: undefined }, status: 'running', results: [], hit: undefined,
    engines: { directsearch: { status: 'searching', count: 0, durationMs: 0 } },
  };
  const found = { status: 'found', count: 1, durationMs: 76_000 } as const;
  let opened = false;
  await page.route(`**/api/v1/jobs/${jobId}`, (route) => {
    const current = opened ? { ...job, query: running.query, engines: { directsearch: found },
      results: [{ ...job.results[0], postedAt: '2023-11-02T15:10:00Z' }] } : running;
    opened = true;
    return route.fulfill({ json: current });
  });
  const archive = {
    group: 'alt.binaries.fixture',
    workers: [
      { first: '1', last: '21', scanned: 21, total: 21 },
      { first: '9007199254740993', last: '9007199254741013', scanned: 21, total: 21 },
    ],
    match: { position: '9007199254741003', postedAt: '2023-11-02T15:10:00Z' },
  };
  await page.route(`**/api/v1/jobs/${jobId}/events`, (route) => route.fulfill({
    contentType: 'text/event-stream', body: [
      `event: snapshot\ndata: ${JSON.stringify(running)}\n\n`,
      `event: progress\ndata: ${JSON.stringify({ engine: 'directsearch', scanned: 42, total: 42, archive })}\n\n`,
      `event: engine\ndata: ${JSON.stringify({ engine: 'directsearch', ...found })}\n\n`,
      'event: done\ndata: {"status":"done"}\n\n',
    ].join(''),
  }));
  await page.goto(`/jobs/${jobId}`);
  const lane = page.getByRole('button', { name: /Direct search.*Found 1 in 1 min 16 s · Posted Nov 2, 2023/ });
  await expect(lane).toBeVisible();
  await expect(lane.locator('.worker-span').first().locator('.worker-hit')).toHaveCount(0);
  const marker = lane.locator('.worker-span').nth(1).locator('.worker-hit');
  await expect(marker).toHaveAttribute('title', /Matched article 9,007,199,254,741,003 · Posted Nov 2, 2023.*3:10:00\sPM UTC/);
  await expect(marker).toHaveAttribute('style', /left: 50%/);
  await page.screenshot({ path: testInfo.outputPath('direct-search-posted-match.png'), fullPage: true, animations: 'disabled' });
  await expect(page.locator('td time[datetime]').filter({ visible: true })).toHaveAttribute('title', /Posted Nov 2, 2023.*3:10:00\sPM UTC/);
});

test('a broad Direct search explains how to refine it and offers no NZB', async ({ page }, testInfo) => {
  await mockAPI(page);
  const broad: Job = {
    ...job, status: 'failed', results: [], hit: undefined,
    error: { code: 'engine_failed', message: 'The selected engines could not complete the search.' },
    engines: { directsearch: {
      status: 'error', count: 0, durationMs: 4500,
      error: 'Search too broad. Paste the full Usenet header or enter a more specific term.',
    } },
  };
  await page.route(`**/api/v1/jobs/${jobId}`, (route) => route.fulfill({ json: broad }));
  await page.route(`**/api/v1/jobs/${jobId}/events`, (route) => route.fulfill({
    contentType: 'text/event-stream', body: `event: snapshot\ndata: ${JSON.stringify(broad)}\n\n`,
  }));
  await page.goto(`/jobs/${jobId}`);
  await expect(page.getByRole('button', { name: /Direct search.*Search too broad.*full Usenet header/ })).toBeVisible();
  await expect(page.getByText('The selected engines could not complete the search.')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Download NZB' })).toHaveCount(0);
  await page.screenshot({ path: testInfo.outputPath('direct-search-refine-query.png'), fullPage: true, animations: 'disabled' });
  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  await expect(page.getByLabel('Header', { exact: true })).toBeFocused();
});

test('a running Direct search can be cancelled', async ({ page }) => {
  await mockAPI(page);
  let current: Job = {
    ...job, status: 'running', results: [], hit: undefined,
    engines: { directsearch: { status: 'searching', count: 0, durationMs: 0 } },
  };
  await page.route(`**/api/v1/jobs/${jobId}`, (route) => {
    if (route.request().method() === 'DELETE') {
      current = { ...current, status: 'cancelled', engines: {
        directsearch: { status: 'skipped', count: 0, durationMs: 100 },
      } };
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: current });
  });
  await page.route(`**/api/v1/jobs/${jobId}/events`, (route) => route.fulfill({
    contentType: 'text/event-stream', body: `event: snapshot\ndata: ${JSON.stringify(current)}\n\n`,
  }));
  await page.goto(`/jobs/${jobId}`);
  await page.getByRole('button', { name: 'Cancel search' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Search cancelled.' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Search again' })).toBeVisible();
});

test('a search with no matches offers diagnostics without prompting for a date', async ({ page }, testInfo) => {
  const { searches } = await mockAPI(page);
  const emptyJob: Job = {
    ...job, hit: undefined, results: [],
    engines: {
      easynews: { status: 'none', count: 0, durationMs: 2100 },
      directsearch: { status: 'skipped', count: 0, durationMs: 0, error: 'direct search needs a post date' },
    },
  };
  await page.route('**/api/v1/engines', (route) => route.fulfill({ json: [
    { name: 'easynews', enabled: true, order: 1 },
    { name: 'directsearch', enabled: true, order: 2 },
  ] }));
  await page.route(`**/api/v1/jobs/${jobId}`, (route) => route.fulfill({ json: emptyJob }));
  await page.route(`**/api/v1/jobs/${jobId}/events`, (route) => route.fulfill({
    contentType: 'text/event-stream', body: `event: snapshot\ndata: ${JSON.stringify(emptyJob)}\n\n`,
  }));
  await page.setViewportSize({ width: 320, height: 844 });
  await page.goto(`/jobs/${jobId}`);
  await expect(page.getByRole('heading', { name: 'No matching posts' })).toBeVisible();
  await page.getByText('Search engines', { exact: true }).click();
  await expect(page.getByRole('button', { name: /Direct search.*needs a post date/ })).toBeVisible();
  await expect(page.getByText('Review the engine results or try another header.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Prepare Direct search' })).toHaveCount(0);
  await page.screenshot({ path: testInfo.outputPath('search-no-matches-and-diagnostics.png'), fullPage: true, animations: 'disabled' });
  expect(searches).toEqual([]);
});

test('Search enables undated Direct search for groups with indexed headers', async ({ page }) => {
  const indexed = 'alt.binaries.indexed';
  const unindexed = 'alt.binaries.unindexed';
  const { searches } = await mockAPI(page, { sabConfigured: true, checksAvailable: true, directArchiveGroups: [indexed] });
  await page.route('**/api/v1/config', (route) => route.fulfill({ json: {
    fields: { 'engines.directsearch.groups': { value: [indexed, unindexed] } },
  } }));
  await page.route('**/api/v1/engines', (route) => route.fulfill({ json: [
    { name: 'nzbindex', enabled: true, order: 1 },
    { name: 'directsearch', enabled: true, order: 2 },
  ] }));
  await page.goto('/search');
  await page.getByText('Search engine options', { exact: false }).click();
  const direct = page.getByRole('checkbox', { name: 'Direct search', exact: true });
  const indexedGroup = page.getByRole('checkbox', { name: indexed, exact: true });
  await expect(direct).toBeChecked();
  const workers = page.getByLabel('Direct search workers');
  await expect(workers).toHaveValue('4');
  await indexedGroup.uncheck();
  await expect(direct).toBeDisabled();
  await expect(workers).toHaveCount(0);
  await expect(page.getByText('Import saved headers for a selected group from Headers to use Direct search.')).toBeVisible();
  await indexedGroup.check();
  await expect(direct).toBeEnabled();
  await workers.selectOption('8');
  await expect(page).toHaveURL(/direct_workers=8/);
  await expect(page.getByText('Direct search uses imported headers in the selected groups.')).toBeVisible();
  await page.getByRole('checkbox', { name: 'NZBIndex', exact: true }).uncheck();
  await page.getByLabel('Header', { exact: true }).fill('EXAMPLE123');
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  await expect.poll(() => searches).toEqual([expect.objectContaining({ engines: ['directsearch'], directWorkers: 8 })]);
  expect(searches[0]).not.toHaveProperty('date');

  let resolveCapabilities!: () => void;
  const pendingCapabilities = new Promise<void>((resolve) => { resolveCapabilities = resolve; });
  await page.route('**/api/v1/capabilities', async (route) => {
    await pendingCapabilities;
    await route.fulfill({ json: { sabConfigured: true, checksAvailable: true, directArchiveGroups: [indexed] } });
  });
  await page.goto('/search?header=EXAMPLE123&engines=directsearch&direct_workers=2');
  await expect(page.getByLabel('Header', { exact: true })).toHaveValue('EXAMPLE123');
  expect(searches).toHaveLength(1);
  resolveCapabilities();
  await expect.poll(() => searches).toHaveLength(2);
  expect(searches[1]).toMatchObject({ engines: ['directsearch'], directWorkers: 2 });
  expect(searches[1]).not.toHaveProperty('date');
});

test('dated links still support a live Direct search', async ({ page }) => {
  const { searches } = await mockAPI(page);
  await page.route('**/api/v1/engines', (route) => route.fulfill({ json: [
    { name: 'nzbindex', enabled: true, order: 1 },
    { name: 'directsearch', enabled: true, order: 2 },
  ] }));

  await page.goto('/search?header=EXAMPLE123&engines=directsearch');
  await expect(page.getByRole('alert')).toContainText('Import saved headers for a selected group from Headers to use Direct search.');
  expect(searches).toEqual([]);

  const group = 'alt.binaries.fixture';
  await page.goto(`/search?header=EXAMPLE123&engines=directsearch&date=2026-12-07&group=${group}&auto=0`);
  await page.getByText('Search engine options', { exact: false }).click();
  await expect(page.getByText('Live search date 2026-12-07')).toBeVisible();
  await expect(page.locator('input[type=date]')).toHaveCount(0);
  await expect(page.getByRole('checkbox', { name: 'Direct search', exact: true })).toBeChecked();
  await expect(page.getByRole('checkbox', { name: 'Direct search', exact: true })).toBeEnabled();
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  await expect.poll(() => searches).toEqual([expect.objectContaining({ date: '2026-12-07', engines: ['directsearch'], groups: [group] })]);
});

test('sample and full checks show saved per-provider completeness', async ({ page }) => {
  await mockAPI(page);
  await page.setViewportSize({ width: 320, height: 844 });
  const scoredJob = { ...job, results: [{ ...job.results[0], complete: 100 }] };
  await page.route(`**/api/v1/jobs/${jobId}`, (route) => route.fulfill({ json: scoredJob }));
  const checkURL = `**/api/v1/results/${resultId}/check`;
  const requests: { full: boolean }[] = [];
  let current: CheckReport;
  await page.route(checkURL, (route) => {
    if (route.request().method() !== 'POST') {
      return current ? route.fulfill({ json: current }) : route.fulfill({ status: 404 });
    }
    const input = route.request().postDataJSON() as { full: boolean };
    requests.push(input);
    current = {
      id: `check-${requests.length}`, resultId, full: input.full, status: input.full ? 'done' : 'running',
      providers: [{ provider: 'example', checked: input.full ? 200 : 30, present: input.full ? 200 : 29, total: input.full ? 200 : 100, done: input.full,
        ...(input.full ? { percent: 100 } : {}) }],
    };
    return route.fulfill({ status: 202, json: { checkId: current.id } });
  });
  await page.route(`**/api/v1/jobs/${jobId}/events`, (route) => route.fulfill({
    contentType: 'text/event-stream', body: [
      'retry: 500\n',
      `event: snapshot\ndata: ${JSON.stringify(scoredJob)}\n\n`,
      current ? `event: check\ndata: ${JSON.stringify({ checkId: current.id, resultId, ...current.providers[0] })}\n\n` : '',
    ].join(''),
  }));
  await page.goto(`/jobs/${jobId}`);
  const row = page.getByRole('button', { name: 'Example Audiobook EXAMPLE123' });
  const indexer = page.getByText('100% from indexer', { exact: true });
  await expect(indexer.filter({ visible: true })).toHaveCount(1);
  await row.press('c');
  await expect(page.getByRole('button', { name: 'Checking 30%' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Check all segments' })).toBeDisabled();
  current = {
    ...current!, status: 'done', providers: [
      { provider: 'example', checked: 100, present: 94, total: 100, done: true, percent: 94 },
      { provider: 'backup', checked: 0, present: 0, total: 100, done: true, error: 'Connection failed.' },
    ],
  };
  await expect(page.getByRole('button', { name: '94.0%', exact: true })).toBeVisible();
  await expect(indexer).toHaveCount(0);
  await expect(page.getByText('100% complete', { exact: false })).toHaveCount(0);
  await expect(page.getByText('94.0% · 94 of 100 present')).toBeVisible();
  await expect(page.getByText('Connection failed.', { exact: true })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  await checkAccessibility(page);
  await page.getByRole('button', { name: 'Check all segments' }).click();
  await expect(page.getByText('Full check', { exact: true })).toBeVisible();
  await expect(page.getByRole('progressbar', { name: 'Available articles on example' })).toHaveAttribute('value', '200');
  await page.reload();
  await row.click();
  await expect(page.getByText('100.0% · 200 of 200 present')).toBeVisible();
  expect(requests).toEqual([{ full: false }, { full: true }]);
});

test('Settings saves stages independently, keeps disabled engines off, and shows pending priority', async ({ page }, testInfo) => {
  await mockAPI(page);
  await page.setViewportSize({ width: 320, height: 844 });
  await page.route('**/api/v1/engines', (route) => route.fulfill({ json: [
    { name: 'nzbindex', enabled: true, order: 1 },
    { name: 'binsearch', enabled: true, order: 2 },
    { name: 'easynews', enabled: false, order: 3, disabledReason: 'Disabled in configuration.' },
    { name: 'directsearch', enabled: true, order: 4 },
  ] }));
  const fields = {
    'engines.nzbindex.stage': { value: 'first', source: 'env', editable: false, reason: 'Set by the deployment environment.' },
    'engines.binsearch.stage': { value: 'first', source: 'default', editable: true, pending: undefined as string | undefined },
    'engines.easynews.stage': { value: 'next', source: 'default', editable: true, pending: undefined as string | undefined },
    'engines.directsearch.stage': { value: 'last', source: 'default', editable: true },
    'engines.easynews.enabled': { value: false, source: 'file', editable: true },
  };
  const patches: unknown[] = [];
  await page.route('**/api/v1/config', (route) => {
    if (route.request().method() === 'PATCH') {
      const patch = route.request().postDataJSON();
      patches.push(patch);
      for (const engine of patch.engines) {
        if (engine.name === 'binsearch') fields['engines.binsearch.stage'].pending = engine.stage;
        if (engine.name === 'easynews') fields['engines.easynews.stage'].pending = engine.stage;
      }
    }
    return route.fulfill({ json: { fields, restartRequired: patches.length > 0 } });
  });

  await page.goto('/settings?section=search');
  const panel = page.getByRole('region', { name: 'Search engines', exact: true });
  const stage = (name: string) => panel.getByRole('combobox', { name: `Search stage for ${name}` });
  const select = stage('BinSearch');
  await expect(stage('NZBIndex')).toBeDisabled();
  await expect(panel.getByText('Set by the deployment environment.')).toBeVisible();
  await expect(panel.getByText('Disabled in configuration.')).toBeVisible();
  await expect(select).toHaveValue('first');
  await expect(stage('Direct search')).toHaveValue('last');
  await select.focus();
  await expect(select).toBeFocused();
  await select.selectOption('last');
  await stage('Easynews').selectOption('last');
  await page.getByLabel('Find a setting').fill('binsearch search stage');
  await expect(page.getByRole('combobox', { name: 'BinSearch search stage' })).toHaveValue('last');
  await page.getByLabel('Find a setting').clear();
  await expect(select).toHaveValue('last');
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByRole('group', { name: 'Settings changes' })).toContainText('Restart nzb-scout to apply them.');
  expect(patches).toEqual([{ engines: [{ name: 'binsearch', stage: 'last' }, { name: 'easynews', stage: 'last' }] }]);
  await page.reload();
  await expect(select).toHaveValue('last');
  await expect(panel.getByText('Active Search first. After restart Search last.')).toBeVisible();
  await expect(panel.getByText('Off', { exact: true })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  await page.screenshot({ path: testInfo.outputPath('settings-engine-priority-mobile.png'), fullPage: true, animations: 'disabled' });
});

test('Settings tests an enabled provider and shows why another is disabled', async ({ page }, testInfo) => {
  await mockAPI(page);
  let tested = false;
  await page.route('**/api/v1/providers', (route) => route.fulfill({ json: [
    { name: 'example', host: 'news.example.net', connections: 4 },
    { name: 'backup', host: 'backup.example.net', connections: 1, disabledReason: 'Missing NNTP credentials' },
  ] }));
  await page.route('**/api/v1/providers/example/test', (route) => {
    tested = route.request().method() === 'POST';
    expect(route.request().postDataJSON()).toEqual({ group: 'alt.binaries.mp3.abooks' });
    return route.fulfill({ json: { ok: true, latencyMs: 18, overview: 'xhdr' } });
  });
  await page.goto('/settings');
  await expect(page.getByText('Missing NNTP credentials')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Test connection to backup' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Test connection to example' }).press('Enter');
  await expect(page.getByRole('status').filter({ hasText: 'Connected in 18 ms · overview: xhdr' })).toBeVisible();
  expect(tested).toBe(true);
  await page.getByRole('region', { name: 'Providers' }).screenshot({ path: testInfo.outputPath('provider-connection-diagnostic.png'), animations: 'disabled' });
});

test('an engine diagnostic shows the current HTTP error beside the recorded success', async ({ page }, testInfo) => {
  await mockAPI(page);
  await page.route('**/api/v1/engines', (route) => route.fulfill({ json: [
    { name: 'binsearch', enabled: true, order: 1, healthy: true, lastOk: createdAt, p50Ms: 237 },
  ] }));
  await page.route('**/api/v1/engines/binsearch/test', (route) => route.fulfill({ json: {
    ok: false, latencyMs: 42, code: 'http_status', httpStatus: 403, error: 'The search engine returned HTTP 403.',
  } }));
  await page.goto('/settings');
  await page.getByRole('button', { name: 'Search & engines', exact: true }).click();
  const row = page.getByRole('listitem').filter({ hasText: 'BinSearch' });
  await expect(row.getByText(/Latest attempt passed/)).toBeVisible();
  await row.getByRole('button', { name: 'Test BinSearch', exact: true }).click();
  await expect(row.getByRole('status')).toHaveText('The search engine returned HTTP 403.');
  await expect(row.getByText(/Recorded success/)).toBeVisible();
  await expect(row.getByText(/Latest attempt passed/)).toHaveCount(0);
  await row.screenshot({ path: testInfo.outputPath('engine-test-http-error.png'), animations: 'disabled' });
});

test('connection setup saves write-only credentials and imports SABnzbd server details', async ({ page }, testInfo) => {
  await mockAPI(page);
  await page.setViewportSize({ width: 320, height: 844 });
  const setupKey = 'fixture-setup-key';
  const fields = {
    'server.base_url': { value: 'https://nzb.example.net', source: 'env', editable: false, envVar: 'NZBSCOUT_SERVER_BASE_URL' },
    'sabnzbd.url': { value: 'https://sab.example.net', source: 'env', editable: false, reason: 'Set by the deployment environment.', envVar: 'NZBSCOUT_SABNZBD_URL' },
    'sabnzbd.api_key': { set: false, source: 'file', editable: true, envVar: 'NZBSCOUT_SABNZBD_API_KEY', envFileVar: 'NZBSCOUT_SABNZBD_API_KEY_FILE' },
    'nzbking.username': { set: false, source: 'default', editable: true, envVar: 'NZBSCOUT_NZBKING_USERNAME', envFileVar: 'NZBSCOUT_NZBKING_USERNAME_FILE' },
    'nzbking.password': { set: false, source: 'default', editable: true, envVar: 'NZBSCOUT_NZBKING_PASSWORD', envFileVar: 'NZBSCOUT_NZBKING_PASSWORD_FILE' },
  };
  const providerFields = {
    'providers.Provider-East.name': { pending: 'Provider-East', source: 'file', editable: false },
    'providers.Provider-East.host': { pending: 'east.example.net', source: 'file', editable: true },
    'providers.Provider-East.port': { pending: 119, source: 'file', editable: true },
    'providers.Provider-East.tls': { pending: false, source: 'file', editable: true },
    'providers.Provider-East.connections': { pending: 8, source: 'file', editable: true },
    'providers.Provider-East.username': { set: false, pendingSet: true, source: 'file', editable: true },
    'providers.Provider-East.password': { set: false, pendingSet: true, source: 'file', editable: true },
  };
  const changes: unknown[] = [];
  const tested: unknown[] = [];
  let discoveries = 0;
  await page.route('**/api/v1/config', (route) => route.fulfill({ json: {
    fields, setupEnabled: true, restartRequired: changes.length > 0,
  } }));
  await page.route('**/api/v1/setup**', (route) => {
    const request = route.request();
    if (request.headers()['x-nzb-scout-setup-key'] !== setupKey) {
      return route.fulfill({ status: 401, json: { error: { message: 'Enter the setup key to continue.' } } });
    }
    const path = new URL(request.url()).pathname;
    if (path.endsWith('/sab/test')) {
      expect(request.method()).toBe('POST');
      tested.push(request.postDataJSON());
      return route.fulfill({ json: { ok: true, latencyMs: 24 } });
    }
    if (path.endsWith('/sab/servers')) {
      if (++discoveries === 1) return route.fulfill({ status: 502, json: { error: { message: 'SABnzbd configuration reads are unavailable.' } } });
      return route.fulfill({ json: [{ name: 'Provider East', host: 'east.example.net', port: 119, tls: false, connections: 8 }] });
    }
    if (request.method() === 'PATCH') changes.push(request.postDataJSON());
    return route.fulfill({ json: {
      fields: {
        ...fields, ...changes.length && { 'sabnzbd.api_key': { ...fields['sabnzbd.api_key'], pendingSet: true } },
        ...changes.length > 1 && {
          'nzbking.username': { ...fields['nzbking.username'], pendingSet: true },
          'nzbking.password': { ...fields['nzbking.password'], pendingSet: true },
        },
        ...changes.length > 2 && providerFields,
      },
      setupEnabled: true, restartRequired: changes.length > 0,
    } });
  });
  await page.goto('/settings');
  const setup = page.getByRole('region', { name: 'Connection setup' });
  const key = setup.getByLabel('Setup key', { exact: true });
  await key.fill('incorrect-fixture-key');
  await key.press('Enter');
  await expect(setup.getByRole('alert')).toHaveText('Enter the setup key to continue.');
  await key.fill(setupKey);
  await key.press('Enter');

  const sab = setup.getByRole('form', { name: 'Connect SABnzbd' });
  await expect(sab.getByText('NZBSCOUT_SABNZBD_URL', { exact: true })).toBeVisible();
  await expect(sab.getByText('sabnzbd.url', { exact: true })).toBeVisible();
  await expect(sab.getByText('NZBSCOUT_SABNZBD_API_KEY_FILE', { exact: true })).toBeVisible();
  await expect(sab.getByLabel('SABnzbd URL')).toHaveCount(0);
  await expect(setup.getByRole('button', { name: 'Lock setup' })).toBeFocused();
  const apiKey = sab.getByLabel('SABnzbd API key');
  await expect(apiKey).toHaveValue('');
  await apiKey.fill('fixture-sab-key');
  await sab.getByRole('button', { name: 'Test connection', exact: true }).click();
  await expect(sab.getByRole('status')).toHaveText('SABnzbd API key verified in 24 ms.');
  expect(tested).toEqual([{ apiKey: 'fixture-sab-key' }]);
  expect(changes).toEqual([]);
  await sab.getByRole('button', { name: 'Save SABnzbd settings' }).press('Enter');
  await expect(apiKey).toHaveValue('');
  await expect(sab.getByText('Credential saved for restart')).toBeVisible();
  await sab.getByRole('button', { name: 'Test saved connection' }).click();
  await expect(sab.getByRole('status')).toHaveText('SABnzbd API key verified in 24 ms.');
  expect(tested).toEqual([{ apiKey: 'fixture-sab-key' }, null]);

  await setup.getByText('NZBKing search', { exact: true }).click();
  const nzbking = setup.getByRole('form', { name: 'NZBKing search' });
  await expect(nzbking.getByText('NZBSCOUT_NZBKING_USERNAME_FILE', { exact: true })).toBeVisible();
  await nzbking.getByLabel('NZBKing username').fill('fixture-king-user');
  await nzbking.getByLabel('NZBKing password').fill('fixture-king-password');
  await nzbking.getByRole('button', { name: 'Save NZBKing settings' }).click();
  await expect(nzbking.getByLabel('NZBKing password')).toHaveValue('');
  await expect(nzbking.getByText('Credential saved for restart')).toHaveCount(2);

  await setup.getByText('NNTP providers', { exact: true }).click();
  const discover = setup.getByRole('button', { name: 'Discover servers from SABnzbd' });
  await discover.click();
  await expect(setup.getByRole('alert')).toHaveText('SABnzbd configuration reads are unavailable.');
  await discover.click();
  await setup.getByLabel('SABnzbd server', { exact: true }).selectOption({ label: 'Provider East (east.example.net)' });
  const provider = setup.getByRole('form', { name: 'NNTP provider' });
  await expect(provider.getByLabel('Provider name')).toHaveValue('Provider-East');
  await expect(provider.getByLabel('NNTP host')).toHaveValue('east.example.net');
  await expect(provider.getByLabel('Use TLS')).not.toBeChecked();
  await expect(provider.getByLabel('NNTP password')).toHaveValue('');
  await provider.getByLabel('NNTP username').fill('fixture-user');
  await provider.getByLabel('NNTP password').fill('fixture-password');
  await provider.getByRole('button', { name: 'Save NNTP provider' }).click();
  await expect(setup.getByText('Connection settings saved. Restart nzb-scout to apply them.')).toBeVisible();
  await expect(provider.getByLabel('Provider', { exact: true })).toHaveValue('Provider-East');
  await expect(provider.getByLabel('NNTP password')).toHaveValue('');
  expect(changes).toEqual([
    { sabnzbd: { api_key: 'fixture-sab-key' } },
    { nzbking: { username: 'fixture-king-user', password: 'fixture-king-password' } },
    { providers: [{ name: 'Provider-East', host: 'east.example.net', port: 119, tls: false, connections: 8, username: 'fixture-user', password: 'fixture-password' }] },
  ]);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  await checkAccessibility(page);
  await page.screenshot({ path: testInfo.outputPath('connection-setup.png'), fullPage: true, animations: 'disabled' });
  await page.reload();
  await expect(key).toHaveValue('');
  await expect(sab).toHaveCount(0);
});

test('connection setup retains independent NNTP drafts and warns before leaving', async ({ page }) => {
  await mockAPI(page);
  const fields = {
    'providers.primary.name': { value: 'primary', source: 'file', editable: false },
    'providers.primary.host': { value: 'primary.example.net', source: 'file', editable: true },
    'providers.primary.password': { set: true, source: 'file', editable: true },
    'providers.secondary.name': { value: 'secondary', source: 'file', editable: false },
    'providers.secondary.host': { value: 'secondary.example.net', source: 'file', editable: true },
    'providers.secondary.password': { set: true, source: 'file', editable: true },
  };
  const changes: unknown[] = [];
  const config = { fields, setupEnabled: true, restartRequired: false };
  await page.route('**/api/v1/config', (route) => route.fulfill({ json: config }));
  await page.route('**/api/v1/setup', (route) => {
    if (route.request().method() === 'PATCH') {
      changes.push(route.request().postDataJSON());
      return route.fulfill({ json: {
        ...config,
        fields: { ...fields, 'providers.secondary.host': { ...fields['providers.secondary.host'], pending: 'new-secondary.example.net' } },
        restartRequired: true,
      } });
    }
    return route.fulfill({ json: config });
  });

  await page.goto('/settings');
  const setup = page.getByRole('region', { name: 'Connection setup' });
  await setup.getByLabel('Setup key', { exact: true }).fill('fixture-setup-key');
  await setup.getByRole('button', { name: 'Unlock setup' }).click();
  await setup.getByText('NNTP providers', { exact: true }).click();
  const form = setup.getByRole('form', { name: 'NNTP provider' });
  const provider = form.getByLabel('Provider', { exact: true });
  const host = form.getByLabel('NNTP host');
  const password = form.getByLabel('NNTP password');
  const save = form.getByRole('button', { name: 'Save NNTP provider' });

  await host.fill('new-primary.example.net');
  await password.fill('fixture-primary-password');
  await provider.selectOption('secondary');
  await expect(host).toHaveValue('secondary.example.net');
  await expect(password).toHaveValue('');
  await host.fill('new-secondary.example.net');
  await save.click();
  await expect(save).toBeDisabled();
  expect(changes).toEqual([{ providers: [{ name: 'secondary', host: 'new-secondary.example.net' }] }]);

  const warning = page.waitForEvent('dialog');
  const navigate = page.getByRole('link', { name: 'History', exact: true }).click();
  const dialog = await warning;
  expect(dialog.type()).toBe('beforeunload');
  await dialog.dismiss();
  await navigate;
  await expect(page).toHaveURL(/\/settings/);

  await provider.selectOption('primary');
  await expect(host).toHaveValue('new-primary.example.net');
  await expect(password).toHaveValue('fixture-primary-password');
  await expect(save).toBeEnabled();
});

test('connection setup checks a selected address before testing draft credentials', async ({ page }) => {
  await mockAPI(page, { sabConfigured: false, checksAvailable: false });
  const fields = {
    'sabnzbd.url': { value: 'http://sabnzbd:8080', source: 'default', editable: true },
    'sabnzbd.api_key': { set: false, source: 'file', editable: true },
  };
  const requests: { path: string; body: unknown }[] = [];
  await page.route('**/api/v1/config', (route) => route.fulfill({ json: {
    fields, setupEnabled: true, restartRequired: false,
  } }));
  await page.route('**/api/v1/setup**', (route) => {
    const request = route.request();
    expect(request.headers()['x-nzb-scout-setup-key']).toBe('fixture-setup-key');
    const path = new URL(request.url()).pathname;
    if (request.method() === 'GET') {
      return route.fulfill({ json: { fields, setupEnabled: true, restartRequired: false } });
    }
    requests.push({ path, body: request.postDataJSON() });
    return route.fulfill({ json: { ok: true, latencyMs: 24 } });
  });
  await page.goto('/settings');
  const setupKey = page.getByLabel('Setup key', { exact: true });
  await setupKey.fill('fixture-setup-key');
  await setupKey.press('Enter');
  const form = page.getByRole('form', { name: 'Connect SABnzbd' });
  const apiKey = form.getByLabel('SABnzbd API key');
  await apiKey.fill('discard-on-address-change');
  const url = 'http://host.docker.internal:8080';
  await form.getByLabel('Common SABnzbd addresses').selectOption(url);
  await expect(form.getByLabel('SABnzbd URL', { exact: true })).toHaveValue(url);
  await expect(apiKey).toHaveValue('');
  expect(requests).toEqual([]);
  await apiKey.fill('fixture-new-key');
  await form.getByRole('button', { name: 'Check address' }).click();
  await expect(form.getByRole('status')).toContainText('SABnzbd answered');
  await form.getByRole('button', { name: 'Test connection', exact: true }).click();
  await expect(form.getByRole('status')).toHaveText('SABnzbd API key verified in 24 ms.');
  expect(requests).toEqual([
    { path: '/api/v1/setup/sab/probe', body: { url } },
    { path: '/api/v1/setup/sab/test', body: { url, apiKey: 'fixture-new-key' } },
  ]);
});

test('search-only deployments export results and explain unavailable optional services', async ({ page }) => {
  const { sent } = await mockAPI(page, { sabConfigured: false, checksAvailable: false });
  const exports: string[] = [];
  let categoryRequests = 0;
  await page.route(`**/api/v1/results/${resultId}/nzb**`, (route) => {
    const query = new URL(route.request().url()).searchParams;
    exports.push(query.get('include_password') ?? '');
    return route.fulfill({
      contentType: 'application/x-nzb',
      headers: { 'Content-Disposition': 'attachment; filename="Example Audiobook.nzb"' },
      body: '<nzb/>',
    });
  });
  await page.route('**/api/v1/sab/categories', (route) => {
    categoryRequests++;
    return route.fulfill({ status: 502, json: { error: { message: 'Could not reach the SABnzbd API.' } } });
  });
  await page.goto(`/jobs/${jobId}`);
  const results = page.getByRole('row').filter({ hasText: 'Example Audiobook EXAMPLE123' });
  await expect(results.getByRole('button', { name: 'Send to SABnzbd' })).toHaveCount(0);
  const [download] = await Promise.all([
    page.waitForEvent('download'),
    results.getByRole('button', { name: 'Download NZB', exact: true }).click(),
  ]);
  expect(download.suggestedFilename()).toBe('Example Audiobook.nzb');
  await results.getByRole('button', { name: /Example Audiobook EXAMPLE123/ }).click();
  await expect(page.getByText(/set up an NNTP provider/i)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Check sample' })).toHaveCount(0);
  await Promise.all([
    page.waitForEvent('download'),
    page.getByRole('button', { name: 'Download with password in filename' }).click(),
  ]);
  expect(exports).toEqual(['', '1']);
  expect(sent).toEqual([]);
  await page.getByRole('link', { name: 'Settings', exact: true }).click();
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await expect(page.getByText('Not configured', { exact: true })).toBeVisible();
  expect(categoryRequests).toBe(0);
  await page.route('**/api/v1/capabilities', (route) => route.fulfill({
    json: { sabConfigured: true, checksAvailable: false },
  }));
  await page.reload();
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await expect(page.getByText('Unavailable', { exact: true })).toBeVisible();
  await expect(page.getByText('Could not reach the SABnzbd API.', { exact: true })).toBeVisible();
  expect(categoryRequests).toBe(1);
});

test('Settings tells you which origin setting to change when a test is rejected', async ({ page }) => {
  await mockAPI(page);
  await page.route('**/api/v1/engines/nzbindex/test', (route) => route.fulfill({
    status: 403, json: { error: { message: "Use this app's origin to change application state." } },
  }));
  await page.goto('/settings');
  await page.getByText('Configure a setup key', { exact: true }).click();
  await expect(page.getByText('NZBSCOUT_SERVER_SETUP_KEY', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Search & engines', exact: true }).click();
  await page.getByRole('button', { name: 'Test NZBIndex' }).click();
  await expect(page.getByText(/NZBSCOUT_SERVER_BASE_URL \(YAML server\.base_url\)/)).toBeVisible();
});

test('Settings finder opens and focuses abook.link setup from Downloads', async ({ page }) => {
  await mockAPI(page);
  await page.route('**/api/v1/abook/status', (route) => route.fulfill({ json: { configured: false } }));
  const fields = { 'abook.api_key': { set: false, source: 'default', editable: true } };
  for (const endpoint of ['config', 'setup']) {
    await page.route(`**/api/v1/${endpoint}`, (route) =>
      route.fulfill({ json: { fields, setupEnabled: true, restartRequired: false } }));
  }
  await page.goto('/settings?section=downloads');
  await page.getByRole('searchbox', { name: 'Find a setting' }).fill('abook.link');
  await page.getByRole('link', { name: 'connection setup', exact: true }).click();
  await expect(page).toHaveURL(/section=connections#abook-setup$/);
  const setup = page.getByRole('region', { name: 'Connection setup', exact: true });
  const key = setup.getByLabel('Setup key', { exact: true });
  await expect(key).toBeFocused();
  await key.fill('fixture-setup-key');
  await setup.getByRole('button', { name: 'Unlock setup' }).click();
  const abookKey = setup.getByLabel('abook.link API key', { exact: true });
  await expect(abookKey).toBeFocused();
  await abookKey.fill('fixture-developer-key');
  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  await page.getByRole('searchbox', { name: 'Find a setting' }).fill('abook.link');
  await page.getByRole('link', { name: 'connection setup', exact: true }).click();
  await expect(abookKey).toBeFocused();
  await expect(abookKey).toHaveValue('fixture-developer-key');
});

test('Settings protects connection drafts and refreshes connection status after restart', async ({ page }) => {
  await mockAPI(page);
  let saved = false;
  let restarted = false;
  let restartRequests = 0;
  const sabURL = 'https://sab.example.net';
  for (const endpoint of ['config', 'setup']) {
    await page.route(`**/api/v1/${endpoint}`, (route) => {
      if (endpoint === 'setup' && route.request().method() === 'PATCH') saved = true;
      return route.fulfill({ json: {
        setupEnabled: true,
        restartRequired: saved && !restarted,
        fields: {
          'sabnzbd.url': {
            value: restarted ? sabURL : '', source: 'file', editable: true,
            ...saved && !restarted && { pending: sabURL },
          },
          'sabnzbd.api_key': {
            set: restarted, source: 'file', editable: true,
            ...saved && !restarted && { pendingSet: true },
          },
          'providers.primary.name': { value: 'primary', source: 'file', editable: false },
          'providers.primary.host': { value: 'news.example.net', source: 'file', editable: true },
        },
      } });
    });
  }
  await page.route('**/api/v1/capabilities', (route) => route.fulfill({ json: { sabConfigured: restarted } }));
  await page.route('**/api/v1/providers', (route) => route.fulfill({
    json: [{ name: 'primary', host: restarted ? 'refreshed.news.example.net' : 'news.example.net', connections: 4 }],
  }));
  await page.route('**/api/v1/engines', (route) => route.fulfill({
    json: [{ name: 'easynews', enabled: restarted, order: 1 }],
  }));
  await page.route('**/api/v1/abook/status', (route) => route.fulfill({ json: { configured: restarted } }));
  await page.route('**/api/v1/server/restart', (route) => {
    restartRequests++;
    restarted = true;
    return route.fulfill({ status: 202, json: { status: 'restarting' } });
  });
  await page.route('**/healthz', (route) => route.fulfill({ contentType: 'text/plain', body: 'ok' }));

  await page.goto('/settings?section=connections#sabnzbd-setup');
  const setup = page.getByRole('region', { name: 'Connection setup', exact: true });
  await setup.getByLabel('Setup key', { exact: true }).fill('fixture-setup-key');
  await setup.getByRole('button', { name: 'Unlock setup' }).click();
  const sab = setup.getByRole('form', { name: 'Connect SABnzbd' });
  await sab.getByLabel('SABnzbd URL', { exact: true }).fill(sabURL);
  await sab.getByLabel('SABnzbd API key', { exact: true }).fill('fixture-sab-key');
  await sab.getByRole('button', { name: 'Save SABnzbd settings' }).click();
  await expect(sab.getByText('Credential saved for restart')).toBeVisible();

  await setup.getByText('NNTP providers', { exact: true }).click();
  const host = setup.getByLabel('NNTP host', { exact: true });
  await host.fill('unsaved.news.example.net');
  await page.getByRole('button', { name: 'Review restart', exact: true }).click();
  const server = page.getByRole('region', { name: 'Server', exact: true });
  await server.getByRole('button', { name: 'Restart server' }).click();
  const confirm = server.getByRole('button', { name: 'Confirm restart' });
  await expect(confirm).toBeDisabled();
  expect(restartRequests).toBe(0);
  await server.getByRole('button', { name: 'Review connection edits' }).click();
  await expect(setup.getByRole('heading', { name: 'Connection setup' })).toBeFocused();
  await expect(host).toHaveValue('unsaved.news.example.net');
  await host.fill('news.example.net');
  await page.getByRole('button', { name: 'Review restart', exact: true }).click();
  await confirm.click();
  await expect(server.getByRole('button', { name: 'Restart server' })).toBeVisible({ timeout: 15000 });
  expect(restartRequests).toBe(1);

  await page.getByRole('button', { name: 'Downloads', exact: true }).click();
  const downloads = page.getByRole('region', { name: 'SABnzbd', exact: true });
  await expect(downloads.getByText('API key verified')).toBeVisible();
  await expect(downloads.getByText('2 available categories')).toBeVisible();
  await page.getByRole('button', { name: 'Search & engines', exact: true }).click();
  await expect(page.getByRole('region', { name: 'Search engines', exact: true }).getByText('On', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Connections', exact: true }).click();
  await expect(page.getByText('refreshed.news.example.net')).toBeVisible();
  await expect(page.getByText('Developer key configured.')).toBeVisible();
  await expect(sab.getByText('Credential set')).toBeVisible();
  await expect(sab.getByText('Credential saved for restart')).toHaveCount(0);
});

test('Settings restarts the server and confirms an active archive run', async ({ page }) => {
  await mockAPI(page);
  const restartBodies: unknown[] = [];
  let conflict = true;
  await page.route('**/api/v1/server/restart', (route) => {
    restartBodies.push(route.request().postDataJSON());
    if (conflict) {
      conflict = false;
      return route.fulfill({
        status: 409,
        json: {
          error: { code: 'archive_running', message: 'A header archive run is active.' },
          run: { provider: 'example', group: 'alt.binaries.fixture', state: 'running', elapsedMs: 1200 },
        },
      });
    }
    return route.fulfill({ status: 202, json: { status: 'restarting' } });
  });
  await page.route('**/healthz', (route) => route.fulfill({ contentType: 'text/plain', body: 'ok\n' }));
  await page.goto('/settings');
  await page.getByRole('searchbox', { name: 'Find a setting' }).fill('restart server');
  const server = page.getByRole('region', { name: 'Server' });
  await expect(server.getByRole('button', { name: 'Restart server' })).toBeVisible();
  await expect(page.getByText('No settings match your search.')).toHaveCount(0);
  await expect(server.getByText('Saved changes will take effect after a restart.')).toHaveCount(0);
  await expect(server.getByText(/restart policy/)).toBeVisible();
  await server.getByRole('button', { name: 'Restart server' }).click();
  expect(restartBodies).toEqual([]);
  const confirm = server.getByRole('button', { name: 'Confirm restart' });
  await expect(confirm).toBeFocused();
  await server.getByRole('button', { name: 'Keep running' }).click();
  expect(restartBodies).toEqual([]);
  await server.getByRole('button', { name: 'Restart server' }).click();
  await confirm.click();
  await expect(server.getByText(/header archive run on example for alt\.binaries\.fixture is active/)).toBeVisible();
  await server.getByRole('button', { name: 'Cancel run and restart' }).click();
  await expect(server.getByText(/Restarting nzb-scout/)).toBeVisible();
  await expect(server.getByRole('button', { name: 'Restart server' })).toBeVisible({ timeout: 15000 });
  expect(restartBodies).toEqual([{}, { confirm: true }]);
});

test('embed mode hides the navigation header and tightens padding', async ({ page }) => {
  await mockAPI(page);
  await page.goto('/search?embed=1');
  await expect(page.locator('.app-bar')).toHaveCount(0);
  await expect(page.locator('.app-main.embedded')).toHaveCount(1);
  await page.goto('/search');
  await expect(page.locator('.app-bar')).toBeVisible();
  await expect(page.locator('.app-main.embedded')).toHaveCount(0);
});

test('an embedded Send & Close posts ready and close messages to the embedder', async ({ page }) => {
  await mockAPI(page);
  const linkedJob: Job = { ...job, query: { ...job.query, sourceUrl: 'https://abook.link/d/101/1', sourceBoard: 'fantasy-4' } };
  await page.route(`**/api/v1/jobs/${jobId}`, (route) => route.fulfill({ json: linkedJob }));
  await page.route(`**/api/v1/jobs/${jobId}/events`, (route) => route.fulfill({
    contentType: 'text/event-stream', body: `event: snapshot\ndata: ${JSON.stringify(linkedJob)}\n\n`,
  }));
  await page.route('**/embed-host', (route) => route.fulfill({
    contentType: 'text/html',
    body: `<!doctype html><html><body><iframe id="modal-frame" src="/jobs/${jobId}?embed=1"></iframe></body></html>`,
  }));
  await page.addInitScript(() => {
    (window as unknown as { embedMessages: unknown[] }).embedMessages = [];
    window.addEventListener('message', (event) => {
      (window as unknown as { embedMessages: unknown[] }).embedMessages.push(event.data);
    });
  });
  await page.goto('/embed-host');
  const frame = page.frameLocator('#modal-frame');
  await frame.getByRole('button', { name: 'Send to SABnzbd', exact: true }).first().click();
  const drawer = frame.getByRole('dialog', { name: 'Send to SABnzbd' });
  // The embedded drawer collapses to a single send action that completes the modal flow.
  await expect(drawer.getByRole('button', { name: 'Send & Close', exact: true })).toHaveCount(0);
  const send = drawer.getByRole('button', { name: 'Send to SABnzbd', exact: true });
  await expect(send).toBeVisible();
  await expect.poll(() => page.evaluate(() =>
    (window as unknown as { embedMessages: { kind?: string }[] }).embedMessages.map((m) => m?.kind),
  )).toContain('ready');
  // The frame reports its location so the embedder's expand control can follow it.
  await expect.poll(() => page.evaluate(() =>
    (window as unknown as { embedMessages: { kind?: string; path?: string }[] }).embedMessages
      .filter((m) => m?.kind === 'navigate').map((m) => m.path),
  )).toContain(`/jobs/${jobId}?embed=1`);
  await send.click();
  await expect.poll(() => page.evaluate(() =>
    (window as unknown as { embedMessages: { kind?: string }[] }).embedMessages.map((m) => m?.kind),
  )).toContain('close');
});

test('Search accepts a max-results cap and shows truncation on saved jobs', async ({ page }) => {
  const { searches } = await mockAPI(page);
  await page.goto('/search?header=EXAMPLE123&max_results=40&auto=0');
  await page.getByText('Search engine options', { exact: false }).click();
  const cap = page.getByLabel(/Max results/);
  await expect(cap).toHaveValue('40');
  await cap.fill('25');
  await expect(page).toHaveURL(/max_results=25/);
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  await expect.poll(() => searches).toEqual([expect.objectContaining({ header: 'EXAMPLE123', maxResults: 25 })]);

  const link = 'nzblnk:?h=LINKED123';
  await page.goto(`/nzblnk?auto=0&max_results=30&link=${encodeURIComponent(link)}`);
  await page.getByText('Search engine options', { exact: false }).click();
  await expect(cap).toHaveValue('30');
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  await expect.poll(() => searches.length).toBe(2);
  expect(searches[1]).toEqual(expect.objectContaining({ header: 'LINKED123', maxResults: 30 }));

  const truncatedJob: Job = {
    ...job,
    query: { ...job.query, maxResults: 25 },
    resultsTruncated: true,
  };
  await page.route(`**/api/v1/jobs/${jobId}`, (route) => route.fulfill({ json: truncatedJob }));
  await page.route(`**/api/v1/jobs/${jobId}/events`, (route) => route.fulfill({
    contentType: 'text/event-stream', body: `event: snapshot\ndata: ${JSON.stringify(truncatedJob)}\n\n`,
  }));
  await page.goto(`/jobs/${jobId}`);
  await expect(page.getByText('The maximum result limit (25) was reached. Additional matches or engine coverage may be missing.')).toBeVisible();
  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  await page.getByText('Search engine options', { exact: false }).click();
  await expect(page.getByLabel(/Max results/)).toHaveValue('25');
});

test('Search rejects invalid max-results URL values before searching', async ({ page }) => {
  const { searches } = await mockAPI(page);
  await page.goto('/search?header=EXAMPLE123&max_results=0');
  await expect(page.getByRole('alert')).toContainText('Set max_results to a whole number from 1 to 10000.');
  expect(searches).toEqual([]);

  await page.goto('/search?header=EXAMPLE123&max_results=2&max_results=4');
  await expect(page.getByRole('alert')).toContainText('Set max_results to a whole number from 1 to 10000.');
  expect(searches).toEqual([]);
});

test('result pagination clamps when live updates shrink the result list', async ({ page }) => {
  await mockAPI(page);
  const rows = Array.from({ length: 60 }, (_, index) => ({
    ...job.results[0],
    id: `${resultId}-live-${index}`,
    subject: `Result ${String(index + 1).padStart(3, '0')} EXAMPLE123`,
    postedAt: new Date(Date.parse(createdAt) - index * 60_000).toISOString(),
  }));
  const liveJob: Job = { ...job, hit: undefined, results: rows };
  let shrunk = false;
  let releaseEvents!: () => void;
  const eventsHeld = new Promise<void>((resolve) => { releaseEvents = resolve; });
  await page.route(`**/api/v1/jobs/${jobId}`, (route) => route.fulfill({
    json: { ...liveJob, results: shrunk ? rows.slice(0, 40) : rows },
  }));
  await page.route(`**/api/v1/jobs/${jobId}/events`, async (route) => {
    await eventsHeld;
    await route.fulfill({
      contentType: 'text/event-stream',
      body: `event: results\ndata: ${JSON.stringify({ results: rows.slice(0, 40) })}\n\n`,
    });
  });

  await page.goto(`/jobs/${jobId}`);
  const results = page.getByRole('region', { name: 'Search results' });
  const subjects = results.locator('button.result-subject');
  await results.getByRole('button', { name: 'Next', exact: true }).click();
  await expect(results.getByText('Page 2 of 2', { exact: true })).toBeVisible();
  await expect(subjects).toHaveCount(10);

  shrunk = true;
  releaseEvents();
  await expect(page.getByRole('heading', { name: '40 posts found' })).toBeVisible();
  await expect(subjects).toHaveCount(40);
  await expect(subjects.first()).toContainText('Result 001');
  await expect(results.getByText(/Page \d+ of \d+/)).toHaveCount(0);
});

test('large search results use numbered pages after global sorting and filtering', async ({ page }) => {
  await mockAPI(page);
  const manyJob: Job = {
    ...job,
    hit: undefined,
    engines: {
      nzbindex: { status: 'found', count: 119, durationMs: 810 },
      binsearch: { status: 'found', count: 1, durationMs: 620 },
    },
    results: Array.from({ length: 120 }, (_, index) => ({
      ...job.results[0],
      id: `${resultId}-batch-${index}`,
      engines: [index === 119 ? 'binsearch' : 'nzbindex'],
      subject: `Result ${String(index + 1).padStart(3, '0')} EXAMPLE123`,
      postedAt: new Date(Date.parse(createdAt) - index * 60_000).toISOString(),
      size: index === 119 ? 10_000_000_000 : index + 1,
    })),
  };
  await page.route(`**/api/v1/jobs/${jobId}`, (route) => route.fulfill({ json: manyJob }));
  await page.route(`**/api/v1/jobs/${jobId}/events`, (route) => route.fulfill({
    contentType: 'text/event-stream', body: `event: snapshot\ndata: ${JSON.stringify(manyJob)}\n\n`,
  }));

  await page.goto(`/jobs/${jobId}`);
  const results = page.getByRole('region', { name: 'Search results' });
  const subjects = results.locator('button.result-subject');
  await expect(page.getByRole('heading', { name: '120 posts found' })).toBeVisible();
  await expect(subjects).toHaveCount(50);
  await expect(results.getByText('Showing 1–50 of 120 posts', { exact: true })).toBeVisible();
  await expect(results.getByText('Page 1 of 3', { exact: true })).toBeVisible();
  await expect(results.getByRole('button', { name: 'Previous', exact: true })).toBeDisabled();
  await expect(results.getByRole('button', { name: 'Next', exact: true })).toBeEnabled();
  await expect(subjects.filter({ hasText: 'Result 120' })).toHaveCount(0);

  await results.getByLabel('Sort').selectOption('size');
  await expect(subjects.first()).toContainText('Result 120');
  await results.getByLabel('Sort').selectOption('newest');
  await expect(subjects.first()).toContainText('Result 001');
  await subjects.first().focus();
  await page.keyboard.press('j');
  await expect(subjects.nth(1)).toBeFocused();

  await results.getByRole('button', { name: 'Next', exact: true }).click();
  await expect(results.getByText('Showing 51–100 of 120 posts', { exact: true })).toBeVisible();
  await page.getByText('Search engines', { exact: true }).click();
  const sweep = page.getByRole('region', { name: 'Search engine activity' });
  await sweep.getByRole('button', { name: /BinSearch/ }).click();
  await expect(page.getByRole('heading', { name: '1 post found' })).toBeVisible();
  await expect(subjects).toHaveCount(1);
  await expect(subjects.first()).toContainText('Result 120');
  await expect(results.getByText(/Showing \d+–\d+ of \d+ posts/)).toHaveCount(0);
  await results.getByRole('button', { name: 'Clear BinSearch filter' }).click();
  await expect(results.getByText('Showing 1–50 of 120 posts', { exact: true })).toBeVisible();

  await results.getByRole('button', { name: 'Next', exact: true }).click();
  await expect(subjects).toHaveCount(50);
  await expect(subjects.first()).toContainText('Result 051');
  await expect(results.getByText('Page 2 of 3', { exact: true })).toBeVisible();
  await results.getByLabel('Per page').selectOption('100');
  await expect(results.getByText('Page 1 of 2', { exact: true })).toBeVisible();
  await expect(results.getByText('Showing 1–100 of 120 posts', { exact: true })).toBeVisible();
  await expect(subjects).toHaveCount(100);
  await results.getByRole('button', { name: 'Next', exact: true }).click();
  await expect(subjects).toHaveCount(20);
  await expect(subjects.first()).toContainText('Result 101');
  await expect(results.getByText('Showing 101–120 of 120 posts', { exact: true })).toBeVisible();
  await expect(results.getByRole('button', { name: 'Next', exact: true })).toBeDisabled();
  await results.getByRole('button', { name: 'Previous', exact: true }).click();
  await expect(subjects).toHaveCount(100);
  await expect(subjects.first()).toContainText('Result 001');
});
