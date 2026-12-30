import { expect, test } from '@playwright/test';
import { spawn, type ChildProcess } from 'node:child_process';
import { createWriteStream } from 'node:fs';
import { readFile } from 'node:fs/promises';
import { resolve } from 'node:path';

const prowlarrURL = 'http://127.0.0.1:18083';
const apiKey = '0123456789abcdef0123456789abcdef';
const headers = { 'X-Api-Key': apiKey };
const engine = 'prowlarr-Scout-Fixture';

test('connect Prowlarr, sync its indexer and fetch an NZB through it', async ({ page, request }, testInfo) => {
  const directory = process.env.SCOUT_INTEGRATION_DIR;
  if (!directory) throw new Error('Start the integration test through integration/prowlarr.sh');

  // Add the fixture as a Generic Newznab indexer, as an operator would.
  const schemas = await (await request.get(prowlarrURL + '/api/v1/indexer/schema', { headers })).json();
  const schema = schemas.find((item: { name: string }) => item.name === 'Generic Newznab');
  expect(schema).toBeDefined();
  for (const field of schema.fields) {
    if (field.name === 'baseUrl') field.value = 'http://127.0.0.1:18084';
  }
  const added = await request.post(prowlarrURL + '/api/v1/indexer', {
    headers, data: { ...schema, name: 'Scout Fixture', enable: true, appProfileId: 1 },
  });
  expect(added.ok(), await added.text()).toBe(true);
  const indexer = await added.json();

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
    await page.goto('/settings?section=connections#prowlarr-setup');
    const setup = page.getByRole('region', { name: 'Connection setup' });
    await setup.getByLabel('Setup key', { exact: true }).fill('fixture-setup-key');
    await setup.getByRole('button', { name: 'Unlock setup' }).click();
    const form = setup.getByRole('form', { name: 'Prowlarr indexers' });
    await form.getByLabel('Prowlarr URL').fill(prowlarrURL);
    await form.getByLabel('Prowlarr API key').fill(apiKey);
    await form.getByRole('button', { name: 'Test connection', exact: true }).click();
    await expect(form.getByRole('status')).toContainText('1 enabled Usenet indexer');
    await capture('01-verified-prowlarr');
    await form.getByRole('button', { name: 'Save Prowlarr settings' }).click();
    await expect(form.getByRole('status')).toContainText('Restart nzb-scout');
    expect(await (await request.get('/api/v1/config')).text()).not.toContain(apiKey);

    await stopScout();
    await startScout();
    await page.goto('/settings?section=search');
    await page.getByRole('button', { name: 'Sync Prowlarr indexers' }).click();
    await expect(page.getByText('Synced 1 Prowlarr indexer.')).toBeVisible();
    await expect(page.getByText('Scout-Fixture (Prowlarr)').first()).toBeVisible();
    await capture('02-synced-indexer');

    await page.goto(`/search?header=alice-wonderland-1865&engines=${engine}`);
    await expect(page.getByText('1 post found')).toBeVisible({ timeout: 30_000 });
    await capture('03-prowlarr-result');

    const search = await request.get('/api/v1/search', {
      params: { header: 'alice-wonderland-1865', engines: engine },
    });
    expect(search.ok()).toBe(true);
    const text = await search.text();
    expect(text).not.toContain(apiKey);
    const job = JSON.parse(text);
    const id = job.results?.[0]?.id ?? job.hit?.resultId ?? job.resultId;
    const nzb = await request.get(`/api/v1/results/${id}/nzb`);
    expect(nzb.ok(), await nzb.text()).toBe(true);
    const expected = await readFile(resolve(directory, 'expected/alice-wonderland-1865.nzb'), 'utf8');
    const messageID = expected.match(/>([^<]+@[^<]+)<\/(?:\w+:)?segment>/)![1];
    expect(await nzb.text()).toContain(messageID);

    // Disabling the indexer in Prowlarr removes its engine at the next sync.
    const disabled = await request.put(`${prowlarrURL}/api/v1/indexer/${indexer.id}`, {
      headers, data: { ...indexer, enable: false },
    });
    expect(disabled.ok()).toBe(true);
    expect(await (await request.post('/api/v1/prowlarr/sync')).json()).toEqual({ indexers: 0 });
    expect(await (await request.get('/api/v1/engines')).text()).not.toContain(engine);
  } finally {
    await stopScout();
    log.end();
  }
});
