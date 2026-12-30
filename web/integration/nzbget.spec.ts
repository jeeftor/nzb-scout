import { expect, test, type APIRequestContext } from '@playwright/test';
import { spawn, type ChildProcess } from 'node:child_process';
import { createWriteStream } from 'node:fs';
import { readFile, readdir } from 'node:fs/promises';
import { resolve } from 'node:path';

const nzbgetURL = 'http://127.0.0.1:18082';
const username = 'fixture-nzbget';
const password = 'fixture-nzbget-password';
const group = 'alt.binaries.fixture';
const bookTitle = "Alice's Adventures in Wonderland";
const bookFile = 'alice-wonderland-1865.txt';

type Item = {
  NZBID: number; NZBName: string; Category: string; Status: string; Parameters: { Name: string; Value: string }[];
};

async function rpc<T>(request: APIRequestContext, method: string, params: unknown[] = []): Promise<T> {
  const response = await request.post(nzbgetURL + '/jsonrpc', {
    headers: { Authorization: 'Basic ' + Buffer.from(`${username}:${password}`).toString('base64') },
    data: { method, params },
  });
  expect(response.ok()).toBe(true);
  return (await response.json()).result;
}

test('connect NZBGet and download a post through it', async ({ page, request }, testInfo) => {
  const directory = process.env.SCOUT_INTEGRATION_DIR;
  if (!directory) throw new Error('Start the integration test through integration/nzbget.sh');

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
    await page.screenshot({ path: testInfo.outputPath(name + '.png'), fullPage: true, animations: 'disabled' });
  }

  try {
    await startScout();
    await page.goto('/settings?section=connections#nzbget-setup');
    const setup = page.getByRole('region', { name: 'Connection setup' });
    await setup.getByLabel('Setup key', { exact: true }).fill('fixture-setup-key');
    await setup.getByRole('button', { name: 'Unlock setup' }).click();
    const form = setup.getByRole('form', { name: 'Connect NZBGet' });
    await form.getByLabel('NZBGet URL').fill(nzbgetURL);
    await form.getByRole('button', { name: 'Check address' }).click();
    await expect(form.getByRole('status')).toContainText('NZBGet answered');
    await form.getByLabel('NZBGet username').fill(username);
    await form.getByLabel('NZBGet password').fill(password);
    await form.getByRole('button', { name: 'Test connection', exact: true }).click();
    await expect(form.getByRole('status')).toContainText('NZBGet login verified');
    await capture('01-verified-nzbget');
    await form.getByRole('button', { name: 'Save NZBGet settings' }).click();
    await expect(form.getByRole('status')).toContainText('Restart nzb-scout');

    const saved = await (await request.get('/api/v1/config')).text();
    expect(saved).not.toContain(password);

    await stopScout();
    await startScout();
    await page.goto('/settings?section=downloads');
    await expect(page.getByRole('heading', { name: 'NZBGet', exact: true })).toBeVisible();
    await expect(page.getByText('Connected', { exact: true })).toBeVisible();
    await capture('02-downloads-settings');

    // Archive the fixture's article so Direct search can use the local index.
    const archived = await request.post(`/api/v1/providers/primary/groups/archive?group=${group}`, {
      data: { positions: 1 },
    });
    expect(archived.ok()).toBe(true);
    await expect.poll(async () => {
      const response = await request.get('/api/v1/providers/primary/groups/index', { params: { group } });
      return (await response.json()).indexedHeaders;
    }, { timeout: 45_000, message: 'Scout indexed the archived header' }).toBe(1);

    await page.goto(`/search?header=alice-wonderland-1865&title=${encodeURIComponent(bookTitle)}` +
      `&group=${group}&engines=directsearch&password=fixture-archive-password`);
    await expect(page.getByText('1 post found')).toBeVisible({ timeout: 15_000 });
    await page.getByRole('button', { name: 'Send to NZBGet' }).click();
    const drawer = page.getByRole('dialog', { name: 'Send to NZBGet' });
    await drawer.getByLabel('Category').selectOption('fixture');
    await drawer.getByRole('checkbox', { name: 'Start paused' }).check();
    await capture('03-send-to-nzbget');
    await drawer.getByRole('button', { name: 'Send to NZBGet' }).click();
    await expect(drawer).toBeHidden();

    await expect.poll(() => rpc<Item[]>(request, 'listgroups', [0]), { message: 'one paused job in the fixture category' })
      .toEqual([expect.objectContaining({ NZBName: bookTitle, Category: 'fixture', Status: 'PAUSED' })]);
    const [job] = await rpc<Item[]>(request, 'listgroups', [0]);
    expect(job.Parameters).toContainEqual({ Name: '*Unpack:Password', Value: 'fixture-archive-password' });
    await expect(page.getByText('Paused', { exact: true }).first()).toBeVisible({ timeout: 15_000 });
    await capture('04-paused-in-nzbget');

    expect(await rpc<boolean>(request, 'editqueue', ['GroupResume', '', [job.NZBID]])).toBe(true);
    await expect.poll(async () => (await rpc<{ Status: string }[]>(request, 'history', [false])).map((item) => item.Status),
      { timeout: 45_000, message: 'NZBGet downloaded and decoded the fixture' }).toEqual([expect.stringMatching(/^SUCCESS\//)]);
    const downloadDir = resolve(directory, 'nzbget/complete');
    const files = await readdir(downloadDir, { recursive: true });
    const output = files.find((file) => file.split('/').at(-1) === bookFile);
    expect(output).toBeDefined();
    expect(await readFile(resolve(downloadDir, output!))).toEqual(
      await readFile(resolve(directory, 'expected', bookFile)),
    );
    await expect(page.getByText('Completed', { exact: true }).first()).toBeVisible({ timeout: 15_000 });
    await capture('05-completed-download');
  } finally {
    await stopScout();
    log.end();
  }
});
