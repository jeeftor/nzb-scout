import { expect, test } from '@playwright/test';
import type { Page } from '@playwright/test';

async function mockShell(page: Page, configured: boolean) {
  await page.route('**/version', (route) => route.fulfill({ json: { version: 'dev' } }));
  await page.route('**/api/v1/header-archive/activity', (route) => route.fulfill({ json: { enabled: false, running: false } }));
  await page.route('**/api/v1/abook/status', (route) => route.fulfill({ json: { configured } }));
}

test('searches abook.link and retries a page without losing results or submitted filters', async ({ page }, testInfo) => {
  await mockShell(page, true);
  await page.setViewportSize({ width: 320, height: 844 });
  const queries: URLSearchParams[] = [];
  let pageAttempts = 0;
  await page.route('**/api/v1/abook/books?*', (route) => {
    const filters = new URL(route.request().url()).searchParams;
    queries.push(filters);
    if (filters.get('before') === 'opaque&cursor') {
      if (++pageAttempts === 1) {
        return route.fulfill({ status: 429, json: { error: { message: 'Try again in 15 seconds.' } } });
      }
      return route.fulfill({ json: {
        items: [{ id: '41', subject: 'Older Release', url: 'https://abook.link/d/41-older-release' }],
        nextBefore: null,
      } });
    }
    if (filters.get('title') !== 'Glass Meridian') {
      return route.fulfill({ json: { items: [], nextBefore: null } });
    }
    return route.fulfill({ json: {
      items: [{
        id: '42', subject: 'Example Author - Glass Meridian', url: 'https://abook.link/d/42-glass-meridian',
        book: { title: 'Glass Meridian', author: 'Example Author', narrator: 'Test Reader' },
        board: { name: 'Fiction', child: { slug: 'science-fiction-7' } },
      }],
      nextBefore: 'opaque&cursor',
    } });
  });

  await page.goto('/abook');
  await expect(page.getByRole('navigation').getByRole('link', { name: 'abook.link' })).toHaveAttribute('aria-current', 'page');
  const signIn = page.getByRole('link', { name: 'Sign in to abook.link', exact: true });
  await expect(signIn).toBeVisible();
  await expect(signIn).toHaveAttribute('href', 'https://abook.link/');
  await expect(signIn).toHaveAttribute('target', '_blank');
  await expect(page.getByText(/page-not-found error/)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Search catalogue' })).toBeDisabled();
  await page.getByLabel('Title', { exact: true }).fill('Glass Meridian');
  await page.getByText('More filters', { exact: true }).click();
  await page.getByLabel('Narrator', { exact: true }).fill('Test Reader');
  await page.getByRole('button', { name: 'Search catalogue' }).click();
  await expect(page.getByRole('heading', { name: 'Glass Meridian' })).toBeVisible();
  const discussion = page.getByRole('link', { name: 'Open discussion for Glass Meridian' });
  await expect(discussion).toHaveAttribute('href', 'https://abook.link/d/42-glass-meridian');
  await expect(discussion).toHaveAttribute('target', '_blank');
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  await page.screenshot({ path: testInfo.outputPath('abook-catalogue-phone.png'), fullPage: true, animations: 'disabled' });
  await page.setViewportSize({ width: 1440, height: 900 });
  await expect(signIn).toBeVisible();
  await page.screenshot({ path: testInfo.outputPath('abook-catalogue-desktop.png'), fullPage: true, animations: 'disabled' });
  await page.setViewportSize({ width: 640, height: 900 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(640);

  await page.getByLabel('Title', { exact: true }).fill('Another Book');
  const more = page.getByRole('button', { name: 'Load more' });
  await more.click();
  await expect(page.getByRole('alert')).toHaveText('Try again in 15 seconds.');
  await expect(discussion).toBeVisible();
  await page.screenshot({ path: testInfo.outputPath('abook-catalogue-pagination-retry.png'), fullPage: true, animations: 'disabled' });

  await more.click();
  await expect(page.getByRole('heading', { name: 'Older Release' })).toBeVisible();
  await expect(more).toHaveCount(0);
  expect(queries.map((query) => Object.fromEntries(query))).toEqual([
    { title: 'Glass Meridian', narrator: 'Test Reader' },
    { title: 'Glass Meridian', narrator: 'Test Reader', before: 'opaque&cursor' },
    { title: 'Glass Meridian', narrator: 'Test Reader', before: 'opaque&cursor' },
  ]);

  await page.getByRole('button', { name: 'Search catalogue' }).click();
  await expect(page.getByText('No releases found.')).toBeVisible();
  await expect(discussion).toHaveCount(0);
  expect(Object.fromEntries(queries[3])).toEqual({ title: 'Another Book', narrator: 'Test Reader' });
});

test('directs an unconfigured catalogue to Settings and checks a configured key explicitly', async ({ page }, testInfo) => {
  await mockShell(page, false);
  await page.setViewportSize({ width: 320, height: 844 });
  await page.route('**/api/v1/config', (route) => route.fulfill({ json: { fields: {} } }));
  await page.route('**/api/v1/providers', (route) => route.fulfill({ json: [] }));
  await page.route('**/api/v1/engines', (route) => route.fulfill({ json: [] }));
  await page.route('**/api/v1/capabilities', (route) => route.fulfill({ json: {} }));
  let capabilityCalls = 0;
  await page.route('**/api/v1/abook/capabilities', (route) => {
    capabilityCalls++;
    return route.fulfill({ json: { scopes: ['catalogue:read'] } });
  });
  await page.goto('/abook');
  await expect(page.getByText('Catalogue search requires an abook.link API key.', { exact: false })).toBeVisible();
  await expect(page.getByRole('form', { name: 'Search abook.link' })).toHaveCount(0);
  await page.screenshot({ path: testInfo.outputPath('abook-catalogue-setup-required.png'), fullPage: true, animations: 'disabled' });
  await page.getByRole('link', { name: 'Open connection settings' }).click();
  const connection = page.getByRole('region', { name: 'abook.link' });
  await expect(connection.getByText('Security → API keys', { exact: true })).toBeVisible();
  await expect(connection.getByText('Read-only', { exact: true })).toBeVisible();
  await expect(connection.getByText('Create key', { exact: true })).toBeVisible();
  await expect(connection.getByRole('link', { name: 'How to make an abook.link API key' })).toHaveAttribute('href', 'https://abook.link/d/112498-making-an-api-key');
  await expect(connection.getByText('NZBSCOUT_ABOOK_API_KEY_FILE', { exact: true })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  await expect(connection.getByRole('button', { name: 'Test abook.link connection' })).toHaveCount(0);

  await page.route('**/api/v1/abook/status', (route) => route.fulfill({ json: { configured: true } }));
  await page.reload();
  await expect(connection.getByText('Developer key configured.')).toBeVisible();
  expect(capabilityCalls).toBe(0);
  await connection.getByRole('button', { name: 'Test abook.link connection' }).click();
  await expect(connection.getByRole('status')).toHaveText('Catalogue access verified.');
  await expect(connection.getByText('catalogue:read', { exact: true })).toBeVisible();
  expect(capabilityCalls).toBe(1);

  await page.getByRole('button', { name: 'Advanced', exact: true }).click();
  const settingsSearch = page.getByRole('searchbox', { name: 'Find a setting' });
  for (const query of ['abook.link', 'developer key', 'forum account']) {
    await settingsSearch.fill(query);
    await expect(connection.getByRole('heading', { name: 'Developer key' })).toBeVisible();
    await expect(connection.getByRole('heading', { name: 'Forum account' })).toBeVisible();
    await expect(page.getByRole('region', { name: 'Connection setup' })).toBeVisible();
    await expect(page.getByText('No settings match your search.')).toBeHidden();
  }
  await page.screenshot({ path: testInfo.outputPath('settings-find-abook-forum-account.png'), fullPage: true, animations: 'disabled' });
  await settingsSearch.fill('nonexistent setting');
  await expect(connection).toBeHidden();
  await expect(page.getByText('No settings match your search.')).toBeVisible();
});

test('saves the abook.link API key through authenticated setup without displaying it again', async ({ page }) => {
  await mockShell(page, false);
  await page.route('**/api/v1/config', (route) => route.fulfill({ json: { fields: {}, setupEnabled: true } }));
  await page.route('**/api/v1/providers', (route) => route.fulfill({ json: [] }));
  await page.route('**/api/v1/engines', (route) => route.fulfill({ json: [] }));
  await page.route('**/api/v1/capabilities', (route) => route.fulfill({ json: {} }));
  const setupKey = 'example-setup-key';
  const developerKey = 'example-developer-key';
  const fields = { 'abook.api_key': { editable: true, set: false, source: 'default' } };
  const patches: unknown[] = [];
  await page.route('**/api/v1/setup', (route) => {
    expect(route.request().headers()['x-nzb-scout-setup-key']).toBe(setupKey);
    if (route.request().method() === 'PATCH') {
      patches.push(route.request().postDataJSON());
      return route.fulfill({ json: {
        fields: { 'abook.api_key': { ...fields['abook.api_key'], pendingSet: true } },
        restartRequired: true,
      } });
    }
    return route.fulfill({ json: { fields } });
  });

  await page.goto('/abook');
  await page.getByRole('link', { name: 'Open connection settings' }).click();
  await page.getByRole('link', { name: 'connection setup', exact: true }).click();
  const setup = page.getByRole('region', { name: 'Connection setup' });
  await expect(setup.getByLabel('abook.link API key')).toHaveCount(0);
  await setup.getByLabel('Setup key').fill(setupKey);
  await setup.getByRole('button', { name: 'Unlock setup', exact: true }).click();
  await setup.getByText('abook.link catalogue', { exact: true }).click();
  const form = setup.getByRole('form', { name: 'abook.link catalogue' });
  const keyField = form.getByLabel('abook.link API key');
  await expect(keyField).toHaveAttribute('type', 'password');
  await keyField.fill(developerKey);
  await form.getByRole('button', { name: 'Save abook.link API key' }).click();
  await expect(form.getByRole('status')).toHaveText('Connection settings saved. Restart nzb-scout to apply them.');
  await expect(keyField).toHaveValue('');
  await expect(form.getByText('Credential saved for restart')).toBeVisible();
  await expect(page.getByRole('region', { name: 'abook.link', exact: true }).getByRole('button', { name: 'Test abook.link connection' })).toHaveCount(0);
  expect(patches).toEqual([{ abook: { api_key: developerKey } }]);
});

test('tests forum sign-in in authenticated setup and uses the saved board options in the same tab', async ({ page }, testInfo) => {
  await mockShell(page, true);
  await page.route('**/api/v1/config', (route) => route.fulfill({ json: { fields: {}, setupEnabled: true } }));
  await page.route('**/api/v1/providers', (route) => route.fulfill({ json: [] }));
  await page.route('**/api/v1/engines', (route) => route.fulfill({ json: [] }));
  await page.route('**/api/v1/capabilities', (route) => route.fulfill({ json: {} }));
  await page.route('**/api/v1/setup', (route) => route.fulfill({ json: { fields: {} } }));

  const boards = [{ name: 'Kids / Children', slug: 'kids-children-12' }];
  await page.route('**/api/v1/setup/abook/account/test', (route) => {
    expect(route.request().method()).toBe('POST');
    expect(route.request().headers()['x-nzb-scout-setup-key']).toBe('example-setup-key');
    expect(route.request().postDataJSON()).toEqual({
      identification: 'reader@example.test',
      password: 'example-forum-password',
    });
    return route.fulfill({ json: { boards } });
  });

  const filtersSeen: string[] = [];
  await page.route('**/api/v1/abook/books?*', (route) => {
    filtersSeen.push(new URL(route.request().url()).searchParams.get('board') ?? '');
    return route.fulfill({ json: { items: [], nextBefore: null } });
  });
  await page.goto('/settings#abook-link');
  await page.getByRole('link', { name: 'Open connection setup' }).click();
  const setup = page.getByRole('region', { name: 'Connection setup' });
  await expect(setup.getByText('abook.link forum account', { exact: true })).toHaveCount(0);
  await setup.getByLabel('Setup key').fill('example-setup-key');
  await setup.getByRole('button', { name: 'Unlock setup', exact: true }).click();
  await setup.getByText('abook.link forum account', { exact: true }).click();
  const account = setup.getByRole('form', { name: 'abook.link forum account' });
  await account.getByLabel('Username or email').fill('reader@example.test');
  await account.getByLabel('Forum password').fill('example-forum-password');
  await account.getByRole('button', { name: 'Test forum sign-in' }).click();
  await expect(account.getByRole('status')).toHaveText('Forum sign-in verified.');
  await expect(account.getByLabel('Username or email')).toHaveValue('');
  await expect(account.getByLabel('Forum password')).toHaveValue('');
  expect(await page.evaluate(() => JSON.parse(sessionStorage.getItem('nzb-scout.abook-boards') ?? 'null'))).toEqual(boards);
  await account.screenshot({ path: testInfo.outputPath('abook-forum-sign-in.png'), animations: 'disabled' });

  await page.getByRole('link', { name: 'Search abook.link', exact: true }).click();
  await page.getByLabel('Title', { exact: true }).fill('Example Book');
  await page.getByText('More filters', { exact: true }).click();
  const board = page.getByRole('combobox', { name: 'Board', exact: true });
  await board.selectOption({ label: 'Kids / Children' });
  await page.getByRole('form', { name: 'Search abook.link' }).screenshot({
    path: testInfo.outputPath('abook-board-filter.png'), animations: 'disabled',
  });
  await page.getByRole('button', { name: 'Search catalogue' }).click();
  await expect(page.getByText('No releases found.')).toBeVisible();
  await board.selectOption({ label: 'Enter board slug' });
  await page.getByLabel('Board slug', { exact: true }).fill('manual-board');
  await page.getByRole('button', { name: 'Search catalogue' }).click();
  await expect(page.getByText('No releases found.')).toBeVisible();
  expect(filtersSeen).toEqual(['kids-children-12', 'manual-board']);

  await page.goto('/settings#abook-link');
  await setup.getByLabel('Setup key').fill('example-setup-key');
  await setup.getByRole('button', { name: 'Unlock setup', exact: true }).click();
  await setup.getByText('abook.link forum account', { exact: true }).click();
  await account.getByRole('button', { name: 'Clear saved boards' }).click();
  await expect(account.getByRole('status')).toHaveText('Saved boards cleared.');
  await page.getByRole('link', { name: 'Search abook.link', exact: true }).click();
  await page.getByText('More filters', { exact: true }).click();
  await expect(page.getByLabel('Board slug', { exact: true })).toBeVisible();
  await expect(board).toHaveCount(0);
});
