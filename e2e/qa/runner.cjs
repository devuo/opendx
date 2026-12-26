// Run only against the temporary HTTPS QA server prepared by the Go harness.
// The harness exposes POST buttons at /qa and schedules a two-Driver Snapshot.
'use strict';
delete process.env.DEBUG;
delete process.env.PWDEBUG;
const { existsSync } = require('node:fs');
const { chromium, expect } = require('@playwright/test');

let stage = 'origin check';

async function switchIdentity(page, name) {
  stage = 'local identity switch';
  await page.goto('/qa');
  await page.getByRole('button', { name, exact: true }).click();
  await page.waitForURL('/');
}

async function submitSurvey(page, applicable) {
  stage = 'ratings';
  const next = page.getByRole('button', { name: 'Continue', exact: true });
  await page.locator('input[name="driver:focus_time"][value="5"]').check();
  await page.locator(`input[name="driver:documentation"][value="${applicable ? 5 : 0}"]`).check();
  await next.click();
  stage = 'vote';
  await page.locator('input[name="vote"][value="focus_time"]').check();
  await page.locator('textarea[name="comment:focus_time"]').fill('Synthetic QA comment.');
  await next.click();
  stage = 'allocation';
  const allocations = page.locator('input[name^="not_applicable:"]');
  await expect(allocations.first()).toBeVisible();
  for (const na of await allocations.all()) await na.check();
  await next.click();
  stage = 'outcomes and workflows';
  for (const button of ['Continue', 'Finish survey']) {
    await expect(page.locator('fieldset').first()).toBeVisible();
    for (const question of await page.locator('fieldset').all()) {
      await question.getByRole('radio').first().check();
    }
    await page.getByRole('button', { name: button, exact: true }).click();
  }
  await expect(page.getByText('Your Response was recorded.')).toBeVisible();
}

async function verifyResults(page) {
  stage = 'published results';
  const scored = page.getByRole('row', { name: /^Focus time / }).getByRole('cell');
  await expect(scored.nth(0)).toHaveText('100.0%');
  await expect(scored.nth(1)).toHaveText('3');
  const hidden = page.getByRole('row', { name: /^Documentation / }).getByRole('cell');
  await expect(hidden.nth(0)).toHaveText('Hidden');
  await expect(hidden.nth(1)).toHaveText('Hidden');
}

async function openResults(page) {
  await expect.poll(async () => (await page.goto('/results/1')).status(), { timeout: 15_000 }).toBe(200);
  await page.waitForURL('/results/1');
  await verifyResults(page);
}

async function main() {
  const input = process.argv[2];
  if (!/^https:\/\/127\.0\.0\.1:[1-9]\d{0,4}\/?$/.test(input)) throw new Error();
  const issuer = process.argv[3];
  if (!/^http:\/\/127\.0\.0\.1:[1-9]\d{0,4}$/.test(issuer)) throw new Error();
  const certKey = process.argv[4];
  if (!/^[a-zA-Z0-9+/]{43}=$/.test(certKey)) throw new Error();
  const { origin } = new URL(input);
  stage = 'browser launch';
  const browser = await chromium.launch({
    executablePath: process.platform === 'linux' && existsSync('/usr/bin/chromium')
      ? '/usr/bin/chromium' : undefined,
    args: ['--ignore-certificate-errors-spki-list=' + certKey],
    env: { HOME: process.env.HOME, PATH: process.env.PATH },
  });
  try {
    const context = await browser.newContext({
      baseURL: origin, serviceWorkers: 'block',
    });
    context.setDefaultTimeout(15_000);
    await context.route('**/*', (route) => {
      const url = new URL(route.request().url());
      const authorize = url.origin === issuer && url.pathname === '/openid/connect/authorize';
      return url.origin === origin || authorize ? route.continue() : route.abort();
    });
    const page = await context.newPage();
    const identities = ['OPENDX1', 'OPENDX2', 'OPENDX3'];
    for (const [i, name] of identities.entries()) {
      await switchIdentity(page, name);
      await page.goto('/survey/1');
      await submitSurvey(page, i < 2);
      if (i < 2) {
        stage = 'unpublished results';
        expect((await page.goto('/results/1')).status()).toBe(404);
      }
    }
    await openResults(page);
    for (const name of identities.slice(0, 2)) {
      await switchIdentity(page, name);
      await openResults(page);
    }
    console.log('QA verified 3 submissions, pre-close 404s and published results with suppression for 3 identities.');
  } finally {
    await browser.close();
  }
}

module.exports = { submitSurvey, verifyResults };

if (require.main === module) main().catch(() => {
  console.error('QA browser check failed during ' + stage + '.');
  process.exitCode = 1;
});
