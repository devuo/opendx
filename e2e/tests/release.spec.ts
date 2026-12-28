import { expect, test, type Page } from '@playwright/test';
import { openDelivered, signInWithSlack } from './simulator';

// The release rehearsal: a Snapshot goes from kickoff, through Sign in with
// Slack and survey completion, to published results, with a Slack rate
// limit and a opendx restart on the way. Everything runs against the local
// simulator (cmd/opendx-sim): opendx itself, a fake clock and a loopback fake
// Slack.

const admin = { id: 'U0000001', name: 'Ada Moreno' };
const respondents = [
  { id: 'U0000002', name: 'Ben Okafor' },
  { id: 'U0000003', name: 'Chloe Lindqvist' },
  { id: 'U0000004', name: 'Dev Raman' },
];
const respondentCount = 18; // seeded People in a Team

test.describe.configure({ mode: 'serial' });

async function advanceTo(console: Page, milestone: string) {
  await console.getByRole('button', { name: new RegExp(`^Advance to ${milestone} `) }).click();
  await expect(console.getByRole('heading', { name: 'Fixture' })).toBeVisible();
}

async function advanceBy(console: Page, label: string) {
  await console.getByRole('button', { name: label, exact: true }).click();
  await expect(console.locator('[data-clock]')).toBeVisible();
}

// answerSurvey answers every step of the survey until the Response is
// recorded: the fourth option for each question (Very often, a favorable
// Driver rating), one Vote with a Comment, and
// Not applicable for the Allocations.
async function answerSurvey(page: Page) {
  for (let step = 0; step < 12; step++) {
    if (await page.getByText('Your Response was recorded').isVisible()) {
      return;
    }
    const groups = await page.locator('main form input[type=radio]').evaluateAll((inputs) =>
      [...new Set(inputs.map((i) => (i as HTMLInputElement).name))],
    );
    for (const name of groups) {
      const options = page.locator(`input[type=radio][name="${name}"]`);
      await options.nth(Math.min(3, (await options.count()) - 1)).check();
    }
    const vote = page.locator('input[type=checkbox][name=vote]');
    if ((await vote.count()) > 0) {
      await vote.first().check();
      await page.locator('textarea[name^="comment:"]').first().fill('Rehearsal Comment from the simulator.');
    }
    for (const na of await page.locator('input[type=checkbox][name^="not_applicable:"]').all()) {
      await na.check();
    }
    await page.getByRole('button', { name: /^(Continue|Finish survey)$/ }).click();
    await page.waitForLoadState();
  }
  throw new Error('the survey did not finish');
}

test('kickoff, sign-in, survey completion and published results', async ({ page: console, browser }) => {
  await test.step('reset to the kickoff fixture', async () => {
    await console.goto('/');
    await console.getByLabel('Fixture').selectOption('kickoff');
    await console.getByRole('button', { name: 'Reset scenario' }).click();
    await expect(console.locator('[data-fixture]')).toHaveText('kickoff');
    await expect(console.locator('[data-snapshot]')).toHaveText('Draft');
    await expect(console.locator('[data-clock]')).toHaveText('Mon 2027-01-04 09:00 UTC');
  });

  await test.step('a rate-limited kickoff is retried on the next tick', async () => {
    await console.getByRole('button', { name: 'Rate limit' }).click();
    await expect(console.locator('[data-rate-limit]')).toContainText('next 1 chat.postMessage');
    await advanceTo(console, 'Send date');
    await expect(console.locator('[data-snapshot]')).toHaveText('Open');
    await expect(console.locator('[data-dm]')).toHaveCount(0);

    await console.getByRole('navigation').getByRole('link', { name: 'Slack requests' }).click();
    const posts = console.locator('[data-request][data-method="chat.postMessage"]');
    await expect(posts).toHaveCount(1);
    await expect(posts.first()).toHaveAttribute('data-status', '429');
    await expect(posts.first()).toContainText('Retry-After');

    await advanceBy(console, '+1 minute');
    await expect(posts).toHaveCount(respondentCount + 1);
    await expect(console.locator('[data-request][data-method="chat.postMessage"][data-status="200"]')).toHaveCount(respondentCount);
    await console.getByRole('navigation').getByRole('link', { name: 'Scenario' }).click();
    await expect(console.locator('[data-dm]')).toHaveCount(respondentCount);
  });

  await test.step('restarting opendx keeps the scenario', async () => {
    await console.getByRole('button', { name: 'Restart OpenDX' }).click();
    await expect(console.locator('[data-clock]')).toHaveText('Mon 2027-01-11 00:01 UTC');
    await expect(console.locator('[data-snapshot]')).toHaveText('Open');
    await expect(console.locator('[data-dm]')).toHaveCount(respondentCount);
  });

  for (const person of respondents) {
    await test.step(`${person.name} opens the kickoff DM, signs in and answers`, async () => {
      const context = await browser.newContext();
      const tab = await openDelivered(context, person.id, 'Take survey');
      await signInWithSlack(tab, person.name);
      await expect(tab.getByText('Rate the Drivers')).toBeVisible();
      await answerSurvey(tab);
      await expect(tab.getByText('Your Response was recorded')).toBeVisible();
      await context.close();
    });
  }

  await test.step('the Admin closes the Snapshot after the deadline', async () => {
    await advanceTo(console, 'Deadline passed');
    await expect(console.locator('[data-clock]')).toHaveText('Sat 2027-01-16 00:00 UTC');
    const context = await browser.newContext();
    const tab = await openDelivered(context, admin.id, 'Take survey');
    await signInWithSlack(tab, admin.name);
    await tab.goto(new URL("/", tab.url()).toString());
    await test.step('Overview tells the Admin the Snapshot is ready to close', async () => {
      const attention = tab.getByRole('region', { name: 'Needs attention' });
      await expect(attention.getByText('Close the Snapshot', { exact: true })).toBeVisible();
      await expect(attention.getByRole('link', { name: 'Close Snapshot' })).toBeVisible();
    });
    await test.step('the mobile drawer contains focus and closes from keyboard, pointer or resize', async () => {
      await tab.setViewportSize({ width: 390, height: 844 });
      const menu = tab.getByRole('button', { name: 'Menu', exact: true });
      const drawer = tab.getByRole('dialog', { name: 'Menu' });
      const close = drawer.getByRole('button', { name: 'Close menu' });

      // Give zero-delay timers a turn before the next animation frame.
      const clockStart = Date.UTC(2027, 0, 16);
      await tab.clock.install({ time: clockStart });
      await tab.clock.pauseAt(clockStart + 1_000);
      await menu.press('Enter');
      await tab.clock.runFor(32);
      await expect(close).toBeFocused();
      await tab.clock.resume();

      const firstLink = drawer.getByRole('link', { name: /^OpenDX/ });
      const signOut = drawer.getByRole('button', { name: 'Sign out' });
      await tab.keyboard.press('Shift+Tab');
      await expect(firstLink).toBeFocused();
      await tab.keyboard.press('Shift+Tab');
      await expect(signOut).toBeFocused();
      await tab.keyboard.press('Tab');
      await expect(firstLink).toBeFocused();

      await tab.keyboard.press('Escape');
      await expect(close).toBeHidden();
      await expect(menu).toBeFocused();

      await menu.click();
      await close.click();
      await expect(close).toBeHidden();
      await expect(menu).toBeFocused();

      await menu.click();
      await tab.mouse.click(380, 200); // The backdrop outside the drawer at 390px.
      await expect(close).toBeHidden();
      await expect(menu).toBeFocused();

      await menu.click();
      await expect(close).toBeVisible();
      await tab.setViewportSize({ width: 900, height: 500 });
      await expect(close).toBeHidden();
      await expect(tab.locator('body')).toHaveCSS('overflow-y', 'visible');
      await tab.setViewportSize({ width: 390, height: 844 });
      await expect(menu).toHaveAttribute('aria-expanded', 'false');
      await expect(close).toBeHidden();
    });
    await tab.getByRole('region', { name: 'Needs attention' }).getByRole('link', { name: 'Close Snapshot' }).click();
    await expect(tab).toHaveURL(/\/settings\/snapshot#close$/);
    await expect(tab.locator('#close').getByRole('button', { name: 'Close Snapshot' })).toBeInViewport();
    const progress = tab.getByRole('progressbar', { name: 'Overall Participation' });
    await expect(progress).toBeVisible();
    await expect(progress).toHaveAttribute('aria-valuetext', '3 of 18');
    const closeSnapshot = tab.getByRole('button', { name: 'Close Snapshot' });
    await closeSnapshot.click();
    const confirmation = tab.getByRole('dialog', { name: 'Close this Snapshot?' });
    await expect(confirmation).toContainText('15 of 18 Responses outstanding');
    await expect(confirmation).toContainText('Slack notifications');
    await confirmation.getByRole('button', { name: 'Cancel' }).click();
    await expect(confirmation).toBeHidden();
    await tab.reload();
    await expect(progress).toHaveAttribute('aria-valuetext', '3 of 18');
    await closeSnapshot.press('Enter');
    await confirmation.getByRole('button', { name: 'Close and publish' }).click();
    await expect(tab).toHaveURL(new URL('/', tab.url()).toString());
    await expect(tab.getByRole('heading', { name: 'Overview', exact: true })).toBeVisible();
    await expect(tab.getByText(/^The Snapshot of 11 Jan closed on 16 Jan/)).toBeVisible();
    await test.step('the Admin reaches the newly published Results from the sidebar', async () => {
      await tab.setViewportSize({ width: 1280, height: 900 });
      await tab.getByRole('navigation', { name: 'Main', exact: true }).getByRole('link', { name: 'Results', exact: true }).click();
      await expect(tab).toHaveURL(/\/results\/summary(?:\?|$)/);
      await expect(tab.getByRole('heading', { name: 'Experience Index', exact: true })).toBeVisible();
      await expect(tab.getByLabel('Snapshot', { exact: true }).locator('option:checked')).toHaveText('11 Jan 2027');
    });
    await context.close();
  });

  await test.step('everyone gets the results DM and sees published results', async () => {
    await expect(async () => {
      await console.reload();
      await expect(console.getByRole('link', { name: 'View results' })).toHaveCount(20, { timeout: 500 });
    }).toPass();
    const context = await browser.newContext();
    const tab = await openDelivered(context, respondents[0].id, 'View results');
    await signInWithSlack(tab, respondents[0].name);
    await expect(tab.getByLabel('Snapshot', { exact: true })).toHaveValue(/.+/);
    await expect(tab.getByLabel('Snapshot', { exact: true }).locator('option:checked')).toHaveText('11 Jan 2027');
    // Three Responses meet the Minimum group size, so the scores are shown.
    const index = tab.locator('section').filter({ has: tab.getByRole('heading', { name: 'Experience Index' }) });
    await expect(index.getByText('100', { exact: true })).toBeVisible();
    await expect(tab.getByText('100.0%').first()).toBeVisible();
    await expect(tab.getByRole('row', { name: /^CI pipeline / }).getByRole('cell').nth(1)).toHaveText('3');
    await context.close();
  });
});
