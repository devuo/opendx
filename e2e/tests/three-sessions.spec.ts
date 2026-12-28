import { expect, test, type Page } from '@playwright/test';
import { chooseSlackIdentity, openDelivered, signInWithSlack } from './simulator';

const roster = [
  { id: 'U0000001', name: 'Ada Moreno' },
  { id: 'U0000002', name: 'Ben Okafor' },
  { id: 'U0000003', name: 'Chloe Lindqvist' },
];

// Limit eligibility in this disposable fixture through the Admin's HTTP
// session. Keep the whole directory so the ordinary results audience applies.
async function configureDraft(admin: Page, origin: string) {
  await admin.goto(origin + '/login');
  await chooseSlackIdentity(admin, roster[0].name);
  await expect(admin.getByRole('heading', { name: 'Overview', exact: true })).toBeVisible();
  await admin.goto(origin + '/admin/people');
  const people = await admin.locator('main a[href^="/admin/people/U"]').evaluateAll((links) =>
    links.map((link) => (link as HTMLAnchorElement).pathname),
  );
  expect(people.length).toBeGreaterThan(roster.length);
  for (const path of people) {
    if (roster.some(({ id }) => path.endsWith('/' + id))) continue;
    const result = await admin.request.post(origin + path + '/team', { form: { team_id: '' }, maxRedirects: 0 });
    expect(result.status()).toBe(303);
    expect(result.headers().location).toBe(path + '?assigned=1');
  }
  const drivers = await admin.request.post(origin + '/settings/snapshot/drivers', {
    headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
    data: 'driver=focus_time&driver=documentation',
    maxRedirects: 0,
  });
  expect(drivers.status()).toBe(303);
  await admin.goto(origin + '/settings/snapshot');
  const editor = admin.locator('form[action="/settings/snapshot/messages"]');
  await editor.locator('[name=sender]').selectOption(roster[0].id);
  await editor.locator('#lifecycle-preview-tab').click();
  const preview = editor.locator('#lifecycle-preview-content');
  await expect(preview).toContainText(roster[0].name);
  await editor.locator('[name=sender]').selectOption(roster[1].id);
  await expect(preview).toContainText(roster[1].name);
  await editor.locator('button[type=submit]').click();
  await expect(editor.locator('[name=sender]')).toHaveValue(roster[1].id);
}

async function submitSurvey(page: Page, applicable: boolean) {
  const next = page.getByRole('button', { name: 'Continue' });
  await page.locator('input[name="driver:focus_time"][value="5"]').check();
  await page.locator(`input[name="driver:documentation"][value="${applicable ? 5 : 0}"]`).check();
  await next.click();
  await page.locator('input[name="vote"][value="focus_time"]').check();
  await page.locator('textarea[name="comment:focus_time"]').fill('A synthetic Vote in the simulator.');
  await next.click();
  for (const na of await page.locator('input[name^="not_applicable:"]').all()) await na.check();
  await next.click();
  for (const button of ['Continue', 'Finish survey']) {
    for (const question of await page.locator('fieldset').all()) {
      await question.getByRole('radio').first().check();
    }
    await page.getByRole('button', { name: button }).click();
  }
  await expect(page.getByText('Your Response was recorded.')).toBeVisible();
}

test('three isolated Slack sessions publish only scores meeting the minimum group size', async ({ browser, page: console, context }) => {
  await console.goto('/');
  await console.getByLabel('Fixture').selectOption('kickoff');
  await console.getByRole('button', { name: 'Reset scenario' }).click();
  await expect(console.locator('[data-snapshot]')).toHaveText('Draft');
  const opendx = new URL((await console.getByRole('link', { name: 'Open OpenDX' }).getAttribute('href'))!);
  expect(opendx.hostname).toBe('localhost');
  const admin = await context.newPage();
  await configureDraft(admin, opendx.origin);
  await console.getByRole('button', { name: /^Advance to Send date / }).click();
  await expect(console.locator('[data-snapshot]')).toHaveText('Open');
  await expect(console.getByRole('link', { name: 'Take survey' })).toHaveCount(3);

  const invitation = console.locator('[data-dm][data-recipient="U0000003"]');
  await expect(invitation).toContainText('from Ben Okafor');
  await expect(invitation).toContainText('Chloe, the developer experience survey is open');
  await expect(invitation).toContainText('Due Friday');
  await expect(invitation).toContainText('Comments show your name');

  // Keep all three sessions alive. The Admin is also a Respondent.
  const sessions = [context, await browser.newContext(), await browser.newContext()];
  try {
    const surveys: Page[] = [];
    for (const [i, person] of roster.entries()) {
      const survey = await openDelivered(sessions[i], person.id, 'Take survey');
      if (i !== 0) await signInWithSlack(survey, person.name);
      await expect(survey.getByText('Rate the Drivers')).toBeVisible();
      surveys.push(survey);
    }
    const resultsURL = surveys[0].url().replace('/survey/', '/results/');
    for (const survey of surveys.slice(0, 2)) await submitSurvey(survey, true);
    await admin.goto(opendx.origin + '/settings/snapshot');
    await expect(admin.getByRole('progressbar', { name: 'Overall Participation' })).toHaveAttribute('aria-valuetext', '2 of 3');
    expect((await admin.request.get(resultsURL)).status()).toBe(404);
    await console.reload();
    await expect(console.getByRole('link', { name: 'View results' })).toHaveCount(0);

    await submitSurvey(surveys[2], false);
    await expect(async () => {
      await console.reload();
      await expect(console.locator('[data-snapshot]')).toHaveText('Closed', { timeout: 500 });
      for (const { id } of roster) {
        const dms = console.locator(`[data-dm][data-recipient="${id}"]`);
        await expect(dms.getByRole('link', { name: 'View results' })).toHaveCount(1, { timeout: 500 });
      }
    }).toPass({ timeout: 15_000 });

    for (const [i, person] of roster.entries()) {
      const results = await openDelivered(sessions[i], person.id, 'View results');
      await expect(results).toHaveURL(resultsURL);
      const scored = results.getByRole('row', { name: /^Focus time / }).getByRole('cell');
      await expect(scored.nth(0)).toHaveText('100.0%');
      await expect(scored.nth(1)).toHaveText('3');
      const hidden = results.getByRole('row', { name: /^Documentation / }).getByRole('cell');
      await expect(hidden.nth(0)).toHaveText('Hidden');
      await expect(hidden.nth(1)).toHaveText('Hidden');
    }
  } finally {
    await Promise.all(sessions.slice(1).map((session) => session.close()));
  }
});
