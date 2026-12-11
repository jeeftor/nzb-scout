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
  const signIn = page.getByRole('link', { name: 'Check sign-in', exact: true });
  await expect(signIn).toBeVisible();
  await expect(signIn).toHaveAttribute('href', 'https://abook.link/?nzb_scout_check=1');
  await expect(signIn).toHaveAttribute('target', '_blank');
  await expect(page.getByText('Forum sign-in is unverified.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Search catalogue' })).toBeDisabled();
  await page.getByLabel('Title', { exact: true }).fill('Glass Meridian');
  await expect(page).toHaveURL(/\/abook$/);
  await page.getByText('More filters', { exact: true }).click();
  await page.getByLabel('Narrator', { exact: true }).fill('Test Reader');
  await page.getByRole('button', { name: 'Search catalogue' }).click();
  await expect(page.getByRole('heading', { name: 'Glass Meridian' })).toBeVisible();
  const submittedURL = page.url();
  const results = page.getByRole('region', { name: 'Catalogue results' });
  await expect(results.getByText(/^Applied filters · /)).toContainText('Title Glass Meridian');
  await expect(results.getByText(/^Applied filters · /)).toContainText('Narrator Test Reader');
  await expect(results.getByText('Submit your changes to update these results.')).toBeHidden();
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
  await expect(page).toHaveURL(submittedURL);
  await expect(results.getByText('Submit your changes to update these results.')).toBeVisible();
  const more = page.getByRole('button', { name: 'Load more' });
  await more.click();
  await expect(results.getByRole('alert')).toHaveText('Try again in 15 seconds.');
  await expect(discussion).toBeVisible();
  await page.screenshot({ path: testInfo.outputPath('abook-catalogue-pagination-retry.png'), fullPage: true, animations: 'disabled' });

  await more.click();
  await expect(page.getByRole('heading', { name: 'Older Release' })).toBeVisible();
  await expect(more).toHaveCount(0);
  await expect(page).toHaveURL(submittedURL);
  await expect(results.getByText(/^Applied filters · /)).toContainText('Title Glass Meridian');
  expect(queries.map((query) => Object.fromEntries(query))).toEqual([
    { title: 'Glass Meridian', narrator: 'Test Reader' },
    { title: 'Glass Meridian', narrator: 'Test Reader', before: 'opaque&cursor' },
    { title: 'Glass Meridian', narrator: 'Test Reader', before: 'opaque&cursor' },
  ]);

  await page.getByRole('button', { name: 'Search catalogue' }).click();
  await expect(page.getByText('No releases found.')).toBeVisible();
  await expect(discussion).toHaveCount(0);
  await expect(results.getByText(/^Applied filters · /)).toContainText('Title Another Book');
  await expect(results.getByText('Submit your changes to update these results.')).toBeHidden();
  expect(Object.fromEntries(queries[3])).toEqual({ title: 'Another Book', narrator: 'Test Reader' });
});

for (const { key, label, value } of [
  { key: 'narrator', label: 'Narrator', value: 'Test Reader' },
  { key: 'series', label: 'Series', value: 'Star Saga' },
  { key: 'board', label: 'Board slug', value: 'kids-children-12' },
]) {
  test(`searches the catalogue using only the ${key} filter in the form and shared URL`, async ({ page }) => {
    await mockShell(page, true);
    const queries: Record<string, string>[] = [];
    await page.route('**/api/v1/abook/books?*', (route) => {
      queries.push(Object.fromEntries(new URL(route.request().url()).searchParams));
      return route.fulfill({ json: { items: [], nextBefore: null } });
    });

    await page.goto('/abook');
    await page.getByText('More filters', { exact: true }).click();
    const filter = page.getByLabel(label, { exact: true });
    const search = page.getByRole('button', { name: 'Search catalogue' });
    await filter.fill('   ');
    await expect(search).toBeDisabled();
    await filter.fill(` ${value} `);
    await search.click();
    await expect(page.getByText('No releases found.')).toBeVisible();
    expect(queries).toEqual([{ [key]: value }]);

    const sharedURL = new URL(page.url());
    expect(sharedURL.searchParams.get(key)).toBe(value);
    sharedURL.searchParams.set('auto', '1');
    await page.goto(sharedURL.toString());
    await expect(page.getByText('No releases found.')).toBeVisible();
    expect(queries).toEqual([{ [key]: value }, { [key]: value }]);
  });
}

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
  await connection.screenshot({ path: testInfo.outputPath('abook-developer-key-instructions.png'), animations: 'disabled' });

  await page.route('**/api/v1/abook/status', (route) => route.fulfill({ json: { configured: true } }));
  await page.reload();
  await expect(connection.getByText('Developer key configured.')).toBeVisible();
  expect(capabilityCalls).toBe(0);
  await connection.getByRole('button', { name: 'Test abook.link connection' }).click();
  await expect(connection.getByRole('status')).toHaveText('Catalogue access verified.');
  await expect(connection.getByText('catalogue:read', { exact: true })).toBeVisible();
  await connection.screenshot({ path: testInfo.outputPath('abook-catalogue-access-verified.png'), animations: 'disabled' });
  expect(capabilityCalls).toBe(1);

  await page.getByRole('button', { name: 'Advanced', exact: true }).click();
  const settingsSearch = page.getByRole('searchbox', { name: 'Find a setting' });
  for (const query of ['abook.link', 'developer key']) {
    await settingsSearch.fill(query);
    await expect(connection.getByRole('heading', { name: 'Developer key' })).toBeVisible();
    await expect(page.getByRole('region', { name: 'Connection setup' })).toBeVisible();
    await expect(page.getByText('No settings match your search.')).toBeHidden();
  }
  await page.screenshot({ path: testInfo.outputPath('settings-find-abook-connection.png'), fullPage: true, animations: 'disabled' });
  await settingsSearch.fill('nonexistent setting');
  await expect(connection).toBeHidden();
  await expect(page.getByText('No settings match your search.')).toBeVisible();
});

test('saves the abook.link API key through authenticated setup without displaying it again', async ({ page }, testInfo) => {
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
  const form = setup.getByRole('form', { name: 'abook.link catalogue' });
  const keyField = form.getByLabel('abook.link API key');
  await expect(keyField).toBeFocused();
  await expect(keyField).toHaveAttribute('type', 'password');
  await keyField.fill(developerKey);
  await form.getByRole('button', { name: 'Save abook.link API key' }).click();
  await expect(form.getByRole('status')).toHaveText('Connection settings saved. Restart nzb-scout to apply them.');
  await expect(keyField).toHaveValue('');
  await expect(form.getByText('Credential saved for restart')).toBeVisible();
  await form.screenshot({ path: testInfo.outputPath('abook-key-saved-for-restart.png'), animations: 'disabled' });
  await expect(page.getByRole('region', { name: 'abook.link', exact: true }).getByRole('button', { name: 'Test abook.link connection' })).toHaveCount(0);
  expect(patches).toEqual([{ abook: { api_key: developerKey } }]);
});

test('runs a shared search from URL params with auto=1 and updates the URL on submission', async ({ page }) => {
  await mockShell(page, true);
  const queries: URLSearchParams[] = [];
  await page.route('**/api/v1/abook/books?*', (route) => {
    queries.push(new URL(route.request().url()).searchParams);
    return route.fulfill({ json: {
      items: [{
        id: '42', subject: 'Example Author - Glass Meridian', url: 'https://abook.link/d/42-glass-meridian',
        book: { title: 'Glass Meridian', author: 'Example Author' },
      }],
      nextBefore: null,
    } });
  });

  await page.goto('/abook?title=Glass%20Meridian&author=Example%20Author&narrator=Test%20Reader&series=Star%20Saga&board=kids-children-12&bogus=ignored&auto=1');
  await expect(page.getByLabel('Title', { exact: true })).toHaveValue('Glass Meridian');
  await expect(page.getByLabel('Author', { exact: true })).toHaveValue('Example Author');
  const applied = page.getByRole('region', { name: 'Catalogue results' }).getByText(/^Applied filters · /);
  await expect(applied).toContainText('Board kids-children-12');
  await page.getByText('More filters', { exact: true }).click();
  await expect(page.getByLabel('Narrator', { exact: true })).toHaveValue('Test Reader');
  await expect(page.getByLabel('Series', { exact: true })).toHaveValue('Star Saga');
  await expect(page.getByLabel('Board slug', { exact: true })).toHaveValue('kids-children-12');
  await expect(page.getByRole('heading', { name: 'Glass Meridian' })).toBeVisible();
  expect(queries).toHaveLength(1);
  expect(Object.fromEntries(queries[0])).toEqual({
    title: 'Glass Meridian',
    author: 'Example Author',
    narrator: 'Test Reader',
    series: 'Star Saga',
    board: 'kids-children-12',
  });
  const submittedURL = page.url();
  const synced = new URL(submittedURL);
  expect(synced.pathname).toBe('/abook');
  expect(synced.searchParams.get('title')).toBe('Glass Meridian');
  expect(synced.searchParams.get('board')).toBe('kids-children-12');
  expect(synced.searchParams.get('bogus')).toBeNull();

  await page.getByLabel('Title', { exact: true }).fill('Another Book');
  await expect(page).toHaveURL(submittedURL);
  await expect(applied).toContainText('Title Glass Meridian');
  await page.getByRole('button', { name: 'Search catalogue' }).click();
  await expect.poll(() => queries.length).toBe(2);
  expect(queries[1].get('title')).toBe('Another Book');
  expect(new URL(page.url()).searchParams.get('title')).toBe('Another Book');
});

test('fills the form from URL params without auto-searching and ignores invalid params', async ({ page }) => {
  await mockShell(page, true);
  let bookCalls = 0;
  await page.route('**/api/v1/abook/books?*', (route) => {
    bookCalls++;
    return route.fulfill({ json: { items: [], nextBefore: null } });
  });

  await page.goto('/abook?author=Example%20Author&narrator=Only%20Narrator&unknown=1');
  await expect(page.getByLabel('Author', { exact: true })).toHaveValue('Example Author');
  await expect(page.getByLabel('Title', { exact: true })).toHaveValue('');
  await page.getByText('More filters', { exact: true }).click();
  await expect(page.getByLabel('Narrator', { exact: true })).toHaveValue('Only Narrator');
  expect(bookCalls).toBe(0);
  await page.getByRole('button', { name: 'Search catalogue' }).click();
  await expect(page.getByText('No releases found.')).toBeVisible();
  expect(bookCalls).toBe(1);
  const url = new URL(page.url());
  expect(url.searchParams.get('author')).toBe('Example Author');
  expect(url.searchParams.get('narrator')).toBe('Only Narrator');
  expect(url.searchParams.get('unknown')).toBeNull();
});

test('does not auto-search when every filter is blank', async ({ page }) => {
  await mockShell(page, true);
  let bookCalls = 0;
  await page.route('**/api/v1/abook/books**', (route) => {
    bookCalls++;
    return route.fulfill({ json: { items: [], nextBefore: null } });
  });

  await page.goto('/abook?narrator=%20%20&series=&unknown=ignored&auto=1');
  await page.getByText('More filters', { exact: true }).click();
  await expect(page.getByLabel('Narrator', { exact: true })).toHaveValue('');
  await expect(page.getByLabel('Series', { exact: true })).toHaveValue('');
  await expect(page.getByRole('button', { name: 'Search catalogue' })).toBeDisabled();
  await page.waitForTimeout(300);
  expect(bookCalls).toBe(0);
});

test('truncates URL filter values to the field limit', async ({ page }) => {
  await mockShell(page, true);
  await page.route('**/api/v1/abook/books?*', (route) => route.fulfill({ json: { items: [], nextBefore: null } }));
  const long = 'x'.repeat(200);
  await page.goto(`/abook?title=${long}&auto=1`);
  await expect(page.getByLabel('Title', { exact: true })).toHaveValue('x'.repeat(120));
  await expect(page.getByText('No releases found.')).toBeVisible();
});

test('filters the catalogue by a manually entered board slug', async ({ page }) => {
  await mockShell(page, true);
  const filtersSeen: (string | null)[] = [];
  await page.route('**/api/v1/abook/books?*', (route) => {
    filtersSeen.push(new URL(route.request().url()).searchParams.get('board'));
    return route.fulfill({ json: { items: [], nextBefore: null } });
  });
  await page.goto('/abook');
  await page.getByLabel('Title', { exact: true }).fill('Example Book');
  await page.getByText('More filters', { exact: true }).click();
  await page.getByLabel('Board slug', { exact: true }).fill('kids-children-12');
  await page.getByRole('button', { name: 'Search catalogue' }).click();
  await expect(page.getByText('No releases found.')).toBeVisible();
  expect(filtersSeen).toEqual(['kids-children-12']);
});
