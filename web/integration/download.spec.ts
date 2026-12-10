import { expect, test } from '@playwright/test';
import { spawn, type ChildProcess } from 'node:child_process';
import { createWriteStream } from 'node:fs';
import { readFile, readdir } from 'node:fs/promises';
import { resolve } from 'node:path';

const sabURL = 'http://127.0.0.1:18081';
const sabKey = '0123456789abcdef0123456789abcdef';
const group = 'alt.binaries.fixture';
const bookTitle = "Alice's Adventures in Wonderland";
const bookFile = 'alice-wonderland-1865.txt';

test('set up connections, discover a provider, and download an archived post', async ({ page, request }, testInfo) => {
  const directory = process.env.SCOUT_INTEGRATION_DIR;
  if (!directory) throw new Error('Start the integration test through integration/run.sh');

  let scout: ChildProcess | undefined;
  const log = createWriteStream(testInfo.outputPath('scout.log'));
  async function stopScout() {
    if (!scout || scout.exitCode !== null || scout.signalCode !== null) return;
    const process = scout;
    await new Promise<void>((done) => {
      process.once('exit', () => done());
      process.kill();
    });
  }
  async function startScout() {
    scout = spawn(resolve('../bin/nzb-scout'), ['--config', resolve(directory!, 'config.yaml')], {
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    scout.stdout?.pipe(log, { end: false });
    scout.stderr?.pipe(log, { end: false });
    await expect.poll(async () => {
      try {
        return (await request.get('/readyz', { timeout: 1000 })).ok();
      } catch {
        return false;
      }
    }, { timeout: 10_000, message: 'Scout is ready' }).toBe(true);
  }
  async function capture(name: string) {
    await page.evaluate(() => window.scrollTo({ top: 0, behavior: 'instant' }));
    await page.screenshot({ path: testInfo.outputPath(name + '.png'), fullPage: true, animations: 'disabled' });
  }

  try {
    await startScout();
    await page.goto('/getting-started');
    await expect(page.getByRole('heading', { name: 'Get started' })).toBeVisible();
    const checklist = page.getByRole('region', { name: 'Optional setup' });
    const sabTask = checklist.getByRole('listitem').filter({
      has: page.getByRole('heading', { name: 'Send to SABnzbd', exact: true }),
    });
    const setupLink = sabTask.getByRole('link', { name: 'Open connection setup' });
    await expect(setupLink).toBeVisible();
    await capture('01-getting-started');
    await setupLink.click();

    const setup = page.getByRole('region', { name: 'Connection setup' });
    await setup.getByLabel('Setup key', { exact: true }).fill('fixture-setup-key');
    await setup.getByRole('button', { name: 'Unlock setup' }).click();
    const sab = setup.getByRole('form', { name: 'Connect SABnzbd' });
    await sab.getByLabel('SABnzbd URL').fill(sabURL);
    await sab.getByRole('button', { name: 'Check address' }).click();
    await expect(sab.getByRole('status')).toContainText('SABnzbd answered');
    await sab.getByLabel('SABnzbd API key').fill(sabKey);
    await sab.getByRole('button', { name: 'Test connection', exact: true }).click();
    await expect(sab.getByRole('status')).toContainText('SABnzbd API key verified');
    await capture('02-verified-sabnzbd');
    await sab.getByRole('button', { name: 'Save SABnzbd settings' }).click();
    await expect(sab.getByRole('status')).toContainText('Restart nzb-scout');

    await setup.getByText('NNTP providers', { exact: true }).click();
    await setup.getByRole('button', { name: 'Discover servers from SABnzbd' }).click();
    await setup.getByLabel('SABnzbd server', { exact: true }).selectOption({ label: 'primary (127.0.0.1)' });
    const provider = setup.getByRole('form', { name: 'NNTP provider' });
    await expect(provider.getByLabel('NNTP host')).toHaveValue('127.0.0.1');
    await expect(provider.getByLabel('Port', { exact: true })).toHaveValue('11119');
    await expect(provider.getByLabel('NNTP password')).toHaveValue('');
    await capture('03-discovered-provider');
    await provider.getByLabel('NNTP username').fill('fixture-user');
    await provider.getByLabel('NNTP password').fill('fixture-password');
    await provider.getByRole('button', { name: 'Save NNTP provider' }).click();
    await expect(provider.getByRole('status')).toContainText('Restart nzb-scout');

    await stopScout();
    await startScout();
    await page.goto('/settings');
    await page.getByRole('button', { name: 'Test connection to primary' }).click();
    await expect(page.getByRole('region', { name: 'Providers' }).getByRole('status')).toContainText('Connected');
    await capture('04-active-provider');

    await page.goto('/headers');
    const fetchHeaders = page.getByRole('button', { name: /Fetch [\d,]+ missing positions/ });
    await expect(fetchHeaders).toBeVisible();
    await capture('05-headers-ready');
    await fetchHeaders.click();
    await page.getByRole('dialog', { name: 'Archive all retained headers' }).getByRole('button', { name: 'Start full archive' }).click();
    await expect(page.getByText('Archive run complete.')).toBeVisible({ timeout: 15_000 });
    await expect.poll(async () => {
      const response = await request.get('/api/v1/providers/primary/groups/index', { params: { group } });
      expect(response.ok()).toBe(true);
      return (await response.json()).indexedHeaders;
    }, { timeout: 35_000, message: 'Scout automatically indexed the saved header' }).toBe(1);
    await page.getByRole('button', { name: 'Refresh archive status' }).click();
    await capture('06-archived-header');

    await page.goto('/search');
    const guide = page.getByRole('button', { name: 'Start searching' });
    if (await guide.isVisible()) await guide.click();
    await page.getByLabel('Header', { exact: true }).fill('alice-wonderland-1865');
    await page.getByRole('textbox', { name: 'Title Optional', exact: true }).fill(bookTitle, { timeout: 5000 });
    await capture('07-search-form');
    await page.getByText('Search engine options', { exact: false }).click();
    await page.getByRole('checkbox', { name: 'NZBIndex' }).uncheck();
    await page.getByRole('checkbox', { name: 'Direct search' }).check();
    await page.getByRole('button', { name: 'Search', exact: true }).click();
    await expect(page.getByText('1 post found')).toBeVisible({ timeout: 15_000 });
    await capture('08-direct-search-result');

    await page.getByRole('button', { name: 'Check availability', exact: true }).click();
    await expect(page.getByText('100.0%', { exact: true }).first()).toBeVisible();
    await capture('09-article-availability');

    await page.getByRole('button', { name: 'Send to SABnzbd' }).click();
    const drawer = page.getByRole('dialog', { name: 'Send to SABnzbd' });
    await drawer.getByLabel('Category').selectOption('fixture');
    await capture('10-send-to-sabnzbd');
    await drawer.getByRole('button', { name: 'Send to SABnzbd' }).click();
    await expect(drawer).toBeHidden();
    await expect.poll(async () => {
      const response = await request.get(sabURL + '/api', {
        params: { mode: 'history', output: 'json', apikey: sabKey },
      });
      expect(response.ok()).toBe(true);
      return (await response.json()).history.slots.map((slot: { status: string }) => slot.status);
    }, { timeout: 45_000, message: 'SABnzbd downloaded and decoded the fixture' }).toEqual(['Completed']);
    const downloadDir = resolve(directory, 'sab/complete/fixture');
    const files = await readdir(downloadDir, { recursive: true });
    const output = files.find((file) => file.split('/').at(-1) === bookFile);
    expect(output).toBeDefined();
    expect(await readFile(resolve(downloadDir, output!))).toEqual(
      await readFile(resolve(directory, 'expected', bookFile)),
    );
    await expect(page.getByText('Completed', { exact: true }).first()).toBeVisible({ timeout: 15_000 });
    await capture('11-completed-download');
    await page.getByRole('link', { name: 'History', exact: true }).click();
    await expect(page.getByRole('link', { name: bookTitle, exact: true })).toBeVisible();
    await capture('12-search-history');
  } finally {
    await stopScout();
    log.end();
  }
});
