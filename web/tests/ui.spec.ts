import AxeBuilder from '@axe-core/playwright';
import { expect, test } from '@playwright/test';
import type { Page } from '@playwright/test';
import type { components } from '../src/lib/schema';

type Job = components['schemas']['Job'];
type SendRecord = components['schemas']['SendRecord'];

const jobId = '01ARZ3NDEKTSV4RRFFQ69G5FAV';
const resultId = '01ARZ3NDEKTSV4RRFFQ69G5FAW';
const createdAt = '2026-11-18T18:20:00Z';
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

async function mockAPI(page: Page) {
  const sent: Record<string, unknown>[] = [];
  const searches: Record<string, unknown>[] = [];
  const oneShots: URLSearchParams[] = [];
  const changes: Record<string, unknown>[] = [];
  await page.route(/\/(?:api\/v1\/|version(?:\?|$)|readyz(?:\?|$))/, async (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    switch (path) {
      case '/api/v1/engines': return route.fulfill({ json: [
        { name: 'nzbindex', enabled: true, order: 1, healthy: true, p50Ms: 810 },
        { name: 'easynews', enabled: false, order: 2, disabledReason: 'Missing account credentials' },
      ] });
      case '/api/v1/providers': return route.fulfill({ json: [{ name: 'example', host: 'news.example.net', connections: 4 }] });
      case '/api/v1/config': {
        if (request.method() === 'PATCH') changes.push(request.postDataJSON() as Record<string, unknown>);
        const pending = changes.length ? { pending: false } : {};
        return route.fulfill({ json: {
          fields: {
            'server.base_url': { value: 'https://nzb.example.net', source: 'env', editable: false },
            'sabnzbd.url': { value: 'https://sab.example.net', source: 'env', editable: false },
            'sabnzbd.api_key': { set: true, source: 'env-file', editable: false },
            'search.first_hit': { value: true, ...pending, source: 'file', editable: true },
            'log.level': { value: 'info', source: 'default', editable: true },
          },
          restartRequired: changes.length > 0,
        } });
      }
      case '/api/v1/history': return route.fulfill({ json: { items: [{ job, sends: [send] }] } });
      case '/api/v1/search':
        oneShots.push(new URL(request.url()).searchParams);
        return route.fulfill({ status: 202, json: { job } });
      case '/api/v1/jobs':
        searches.push(request.postDataJSON() as Record<string, unknown>);
        return route.fulfill({ status: 201, headers: { Location: `/api/v1/jobs/${jobId}` }, json: job });
      case `/api/v1/jobs/${jobId}`: return route.fulfill({ json: job });
      case `/api/v1/jobs/${jobId}/events`: return route.fulfill({
        contentType: 'text/event-stream', body: `event: snapshot\ndata: ${JSON.stringify(job)}\n\n`,
      });
      case `/api/v1/results/${resultId}/send`:
        sent.push(request.postDataJSON() as Record<string, unknown>);
        return route.fulfill({ json: send });
      case '/api/v1/sab/categories': return route.fulfill({ json: ['test', 'audio'] });
      case `/api/v1/sab/status/${send.nzoId}`: return route.fulfill({ json: { status: 'paused', percent: 0, eta: '', sizeLeft: '1.1 GB' } });
      case '/readyz': return route.fulfill({ json: { status: 'ready' } });
      case '/version': return route.fulfill({ json: { version: '0.5.0-fixture', commit: 'abc123456789', buildDate: createdAt } });
      default: return route.fulfill({ status: 404, json: { error: { message: 'No browser fixture for this endpoint.' } } });
    }
  });
  return { sent, searches, oneShots, changes };
}

for (const size of [{ name: 'desktop', width: 1440, height: 960 }, { name: 'phone', width: 320, height: 844 }]) {
  for (const colorScheme of ['dark', 'light'] as const) {
    test.describe(`${size.name} ${colorScheme}`, () => {
      test.use({ viewport: { width: size.width, height: size.height }, colorScheme });

      test('navigation and accessibility across the job flow', async ({ page }, testInfo) => {
        await mockAPI(page);
        const navigation = page.getByRole('navigation', { name: 'Main navigation' });
        for (const screen of ['Search', 'History', 'Settings']) {
          if (screen === 'Search') {
            await page.goto(`/jobs/${jobId}`);
            await expect(page.getByText('Example Audiobook EXAMPLE123', { exact: true })).toBeVisible();
          } else {
            await navigation.getByRole('link', { name: screen }).click();
            await expect(page.getByRole('heading', { name: screen, exact: true })).toBeVisible();
            if (screen === 'History') await expect(page.getByText('Example Audiobook', { exact: true }).first()).toBeVisible();
            if (screen === 'Settings') await expect(page.getByText(/0\.5\.0-fixture/)).toBeVisible();
          }
          await expect(navigation.getByRole('link', { name: screen })).toHaveAttribute('aria-current', 'page');
          await expect(page.locator('html')).toHaveAttribute('data-theme', colorScheme);
          expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(size.width);
          await page.screenshot({ path: testInfo.outputPath(`${screen.toLowerCase()}.png`), fullPage: true, animations: 'disabled' });
          const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze();
          expect(violations).toEqual([]);
        }
      });
    });
  }
}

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
  await drawer.press('Escape');
  await expect(drawer).not.toBeVisible();
  await expect(open).toBeFocused();
  await open.press('Enter');
  await drawer.getByLabel('Start paused').check();
  await drawer.getByRole('button', { name: 'Send to SABnzbd', exact: true }).press('Enter');
  await expect.poll(() => sent).toEqual([expect.objectContaining({ paused: true })]);
  expect(searches).toEqual([expect.objectContaining({ header: 'EXAMPLE123' })]);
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
  const server = page.locator('details').filter({ has: page.getByText('Server', { exact: true }) });
  await server.getByText('Server', { exact: true }).click();
  await expect(server.getByText('Environment', { exact: true })).toBeVisible();
  await expect(server.getByText('https://nzb.example.net', { exact: true })).toBeVisible();
  await expect(server.getByRole('textbox')).toHaveCount(0);
  await page.getByRole('checkbox', { name: 'First hit' }).uncheck();
  await page.getByRole('button', { name: 'Save changes' }).press('Enter');
  await expect(page.getByText('Changes saved. Restart nzb-scout to apply them.')).toBeVisible();
  expect(changes).toEqual([{ search: { first_hit: false } }]);
});
