'use strict';

const { readFileSync } = require('node:fs');
const { chromium, expect } = require('@playwright/test');
const { profiles } = require('./profiles.cjs');
const { submitSurvey, verifyResults } = require('./runner.cjs');

let stage = 'configuration';

async function main() {
  const { live, workspace, base, pin, ids, inboxes, date } = JSON.parse(readFileSync(0, 'utf8'));
  if (!/^https:\/\/127\.0\.0\.1:\d+$/.test(base) || !/^[\w+/]{43}=$/.test(pin)) throw Error();
  const dirs = await profiles(process.env.HOME, workspace);
  const sessions = [];

  async function login(page, i, path) {
    stage = 'OPENDX' + (i + 1) + ' sign-in';
    await page.waitForURL(url => url.origin === base && url.pathname === '/login');
    await page.getByRole('link', { name: 'Sign in with Slack' }).click();
    if (live) {
      console.error(stage + ' · confirm Slack consent if prompted');
      await page.bringToFront();
    } else if (new URL(page.url()).origin !== base) {
      await page.getByRole('button', { name: new RegExp('^OPENDX' + (i + 1) + ' ') }).click();
    }
    await page.waitForURL(base + path, { timeout: live ? 180000 : 10000 });
  }

  async function delivered(i, label, path) {
    stage = 'OPENDX' + (i + 1) + ' ' + label;
    const context = sessions[i];
    const inbox = await context.newPage();
    if (live) console.error(stage + ' · opening DM');
    await inbox.goto(inboxes[i], { waitUntil: 'domcontentloaded' });
    const button = inbox.getByRole('link', { name: label, exact: true })
      .or(inbox.getByRole('button', { name: label, exact: true })).last();
    if (!live) {
      await expect(async () => {
        await inbox.reload();
        await expect(button).toBeVisible({ timeout: 300 });
      }).toPass({ timeout: 10000 });
    }
    await button.waitFor({ timeout: live ? 90000 : 5000 });
    await expect(inbox.getByText('[OpenDX QA]', { exact: false }).last()).toBeVisible();
    const [page] = await Promise.all([context.waitForEvent('page', { timeout: 60000 }), button.click()]);
    if (live) console.error(stage + ' · button opened');
    await login(page, i, path);
    await inbox.close();
    return page;
  }

  try {
    for (const dir of dirs) {
      const session = await chromium.launchPersistentContext(dir, {
        headless: !live, acceptDownloads: false, chromiumSandbox: live,
        ignoreDefaultArgs: live ? ['--password-store=basic', '--use-mock-keychain'] : [],
        args: ['--disable-sync', '--ignore-certificate-errors-spki-list=' + pin],
      });
      sessions.push(session);
      session.setDefaultTimeout(live ? 90000 : 15000);
      await session.clearCookies({ name: 'opendx_session', domain: '127.0.0.1' });
    }
    const admin = await sessions[0].newPage();
    await admin.goto(base + '/login');
    await login(admin, 0, '/');
    stage = 'roster and Team';
    async function post(path, form = {}, status = 303) {
      const response = await admin.request.post(base + path, { form, maxRedirects: 0 });
      expect(response.status()).toBe(status);
      return response.headers().location;
    }
    await post('/admin/people/sync');
    await admin.goto(base + '/admin/people');
    const links = await admin.locator('main a[href^="/admin/people/U"], main a[href^="/admin/people/W"]').evaluateAll(
      items => items.map(item => item.pathname.split('/').pop()));
    expect([...new Set(links)].sort()).toEqual([...ids].sort());
    for (const i of [1, 2]) {
      const member = await sessions[i].newPage();
      await member.goto(base + '/login');
      await login(member, i, '/');
      expect((await member.request.get(base + '/admin/people')).status()).toBe(403);
      await sessions[i].request.post(base + '/logout');
    }
    const team = await post('/admin/teams', { name: 'QA rehearsal' });
    expect(team).toMatch(/^\/admin\/teams\/\d+$/);
    const schedule = '/settings/snapshot/schedule';
    const draft = { send_date: date, weeks: '2' };
    for (const [i, id] of ids.entries()) {
      await post('/admin/people/' + id + '/team', { team_id: team.split('/').pop() });
      if (i === 1) await post(schedule, draft, 400);
    }
    stage = 'schedule';
    const drivers = new FormData();
    drivers.append('driver', 'focus_time');
    drivers.append('driver', 'documentation');
    await post('/settings/snapshot/drivers', drivers);
    await post(schedule, draft);
    // Signal the Go harness only after the schedule is saved.
    process.stdout.write('!');
    await admin.goto(base + '/');
    await expect(async () => {
      await admin.reload();
      await expect(admin.getByText(/3 confirmed/).first()).toBeVisible({ timeout: 500 });
    }).toPass({ timeout: 60000 });
    await post('/logout');
    for (const i of [0, 1, 2]) {
      const page = await delivered(i, 'Take survey', '/survey/1');
      stage = 'Response ' + (i + 1);
      await submitSurvey(page, i < 2);
      if (i < 2) {
        expect((await page.request.get(base + '/results/1')).status()).toBe(404);
      }
    }
    stage = 'automatic close';
    await admin.goto(base + '/settings/snapshot');
    await expect(admin.getByText('Closed Snapshot', { exact: false }).first()).toBeVisible();
    for (const i of [0, 1, 2]) {
      await sessions[i].request.post(base + '/logout');
      const page = await delivered(i, 'View results', '/results/1');
      stage = 'published results ' + (i + 1);
      await verifyResults(page);
    }
  } finally {
    await Promise.all(sessions.map(session => session.close()));
  }
}

main().catch(() => {
  console.error('Journey failed during ' + stage);
  process.exitCode = 1;
});
