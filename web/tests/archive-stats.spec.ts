import { expect, test } from '@playwright/test';
import type { components } from '../src/lib/schema';

test('Headers shows saved positions, index backlog, and live speed together', async ({ page }, testInfo) => {
  await page.setViewportSize({ width: 320, height: 900 });
  await page.clock.install();
  const group = 'alt.binaries.fixture';
  let fetchedHeaders = 0;
  let mountAvailable = true;
  let runStatusAvailable = true;
  let archiveReads = 0;
  let indexReads = 0;
  let indexStatus: components['schemas']['GroupIndexStatus'] = {
    state: 'idle', formatVersion: 1, indexedHeaders: 1200, indexedBatches: 3,
    databaseBytes: 12000000, walBytes: 1000, elapsedMs: 0,
  };

  await page.route('**/version', (route) => route.fulfill({ json: { version: '0.23.10' } }));
  await page.route('**/api/v1/**', (route) => {
    switch (new URL(route.request().url()).pathname) {
      case '/api/v1/config':
        return route.fulfill({ json: { fields: {
          'engines.directsearch.provider': { value: 'primary' },
          'engines.directsearch.groups': { value: [group] },
          header_index_auto_import: { value: true },
        } } });
      case '/api/v1/providers':
        return route.fulfill({ json: [{ name: 'primary', host: 'news.example.net', connections: 4 }] });
      case '/api/v1/header-archive':
        return route.fulfill({ json: { state: mountAvailable ? 'ready' : 'unavailable', datasets: mountAvailable ? [{
          provider: 'primary', group, chunkCount: 6, coveredPositions: 60000, storedBytes: 96000,
          savedRanges: [{ first: '41001', last: '101000' }],
        }] : [] } });
      case '/api/v1/header-archive/activity':
        return route.fulfill({ json: { enabled: true, running: false } });
      case '/api/v1/providers/primary/groups/coverage':
        return route.fulfill({ json: { firstArticle: '1', lastArticle: '101000', estimatedArticles: 101000 } });
      case '/api/v1/providers/primary/groups/archive':
        archiveReads++;
        if (!runStatusAvailable) {
          return route.fulfill({ status: 503, json: { error: { message: 'Archive status temporarily unavailable.' } } });
        }
        return route.fulfill({ json: {
          state: 'running', startedAt: '2026-12-10T10:00:00Z', targetPositions: 70000, scannedPositions: fetchedHeaders,
          fetchedHeaders, reusedPositions: 60000, storedBytes: 0, elapsedMs: 1500, fetchElapsedMs: 1500,
        } });
      case '/api/v1/providers/primary/groups/index':
        indexReads++;
        return route.fulfill({ json: indexStatus });
      default:
        return route.fulfill({ status: 404, json: { error: { message: 'Unexpected request for archive statistics fixture.' } } });
    }
  });
  await page.goto('/headers');
  const stats = page.getByLabel(`Archive and index statistics for ${group}`);
  const value = (label: string) => stats.locator('div').filter({ has: page.getByText(label, { exact: true }) }).locator('dd');
  await expect(page.getByRole('region', { name: 'SQLite header index' })).toHaveCount(0);
  await expect(value('Saved positions')).toHaveText('60,000');
  await expect(value('Saved batches')).toHaveText('6');
  await expect(value('Indexed headers')).toHaveText('1,200');
  await expect(value('Indexed batches')).toHaveText('3');
  await expect(value('Estimated pending batches')).toHaveText('3');
  await expect(value('SQLite database (all groups)')).toHaveText('12 MB');
  expect(indexReads).toBe(1);

  await expect.poll(() => archiveReads).toBeGreaterThanOrEqual(2);
  fetchedHeaders = 45;
  await page.clock.runFor(1500);
  await expect(value('Current archive speed')).toHaveText(/^[1-9][\d,]* headers\/min$/);
  await stats.evaluate((element) => element.scrollIntoView({ block: 'center' }));
  await stats.screenshot({ path: testInfo.outputPath('headers-archive-stats-phone.png'), animations: 'disabled' });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);

  indexStatus = { state: 'running', operation: 'rebuild', indexedHeaders: 0, indexedBatches: 0, databaseBytes: 0, walBytes: 0, elapsedMs: 10 };
  await page.clock.runFor(5000);
  await expect.poll(() => indexReads).toBeGreaterThanOrEqual(2);
  await expect(value('Indexed headers')).toHaveText('1,200');
  await expect(value('SQLite database (all groups)')).toHaveText('12 MB');

  indexStatus = { ...indexStatus, operation: 'rebuild', state: 'complete', formatVersion: 2, indexedHeaders: 1450, indexedBatches: 4, databaseBytes: 2000000 };
  await page.clock.runFor(1000);
  await expect(value('Indexed headers')).toHaveText('1,450');
  await expect(value('Estimated pending batches')).toHaveText('2');
  await expect(value('SQLite database (all groups)')).toHaveText('2 MB');

  indexStatus = { ...indexStatus, indexedBatches: 8 };
  await page.clock.runFor(5000);
  await expect(value('Indexed batches')).toHaveText('8');
  await expect(value('Estimated pending batches')).toHaveText('Unavailable');

  runStatusAvailable = false;
  await page.clock.runFor(1500);
  await expect(page.getByText('Archive status temporarily unavailable.')).toBeVisible();
  await expect(page.getByRole('img', { name: `Archive throughput for ${group}:`, exact: false })).toHaveCount(0);
  await expect(value('Current archive speed')).toHaveText('Unavailable');
  runStatusAvailable = true;
  fetchedHeaders = 90;
  await page.clock.runFor(1500);
  await expect(value('Current archive speed')).toHaveText(/^[1-9][\d,]* headers\/min$/);

  mountAvailable = false;
  await page.getByRole('button', { name: 'Refresh archive status' }).click();
  await expect(page.getByText('Archive unavailable', { exact: true })).toBeVisible();
  await expect(value('Current archive speed')).toHaveText('Unavailable');
  await expect(value('Indexed headers')).toHaveText('1,450');
});
