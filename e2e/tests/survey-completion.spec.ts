import { expect, test, type Page } from '@playwright/test';
import { chooseSlackIdentity, openDelivered, signInWithSlack } from './simulator';

// The Draft is edited before kickoff, so the real survey must use the
// Respondent's answer to decide whether to show the CSAT step.
async function configureAudience(page: Page, opendx: string) {
  await page.goto(new URL('/login', opendx).href);
  await chooseSlackIdentity(page, 'Ada Moreno');
  await expect(page.getByRole('heading', { name: 'Overview', exact: true })).toBeVisible();
  await page.goto(new URL('/settings/snapshot/attributes', opendx).href);
  await page.getByLabel('Name', { exact: true }).fill('Role');
  await page.getByLabel('Prompt').fill('Which part of the stack do you work on?');
  await page.getByLabel('Option 1', { exact: true }).fill('Frontend');
  await page.getByLabel('Option 2', { exact: true }).fill('Backend');
  await page.getByRole('button', { name: 'Save Attribute' }).click();
  await expect(page.getByRole('heading', { name: 'Role' })).toBeVisible();
  await page.getByRole('navigation', { name: 'Snapshot settings' }).getByRole('link', { name: 'Snapshot', exact: true }).click();
  await page.locator('input[name=csat][value=issue_tracker]').check();
  await page.getByRole('button', { name: 'Save CSAT selection' }).click();
  await page.locator('a[href="/settings/snapshot/csat/issue_tracker/audience"]').click();
  await page.getByRole('checkbox', { name: 'Role: Frontend' }).check();
  await page.getByRole('button', { name: 'Save Audience' }).click();
  await expect(page.getByText('Audience: Attributes: Role: Frontend')).toBeVisible();
}

test.use({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });

test('resume a survey, confirm a named CSAT Comment and correct Allocation totals by touch', async ({ browser, page: console, context }, info) => {
  await console.goto('/');
  await console.getByLabel('Fixture').selectOption('kickoff');
  await console.getByRole('button', { name: 'Reset scenario' }).click();
  await expect(console.locator('[data-fixture]')).toHaveText('kickoff');
  const admin = await browser.newContext({ viewport: { width: 1280, height: 900 }, isMobile: false, hasTouch: false });
  try {
    const opendx = await console.getByRole('link', { name: 'Open OpenDX' }).getAttribute('href');
    await configureAudience(await admin.newPage(), opendx!);
  } finally {
    await admin.close();
  }
  await console.getByRole('button', { name: /^Advance to Send date / }).click();
  await expect(console.locator('[data-snapshot]')).toHaveText('Open');

  const ratings = await openDelivered(context, 'U0000002', 'Take survey');
  await signInWithSlack(ratings, 'Ben Okafor');
  await expect(ratings.locator('[aria-current=step]')).toHaveText('Step 1');
  await expect(ratings.getByText(/Continue saves/)).toBeVisible();
  for (const question of await ratings.locator('fieldset').all()) {
    await question.locator('label').first().tap();
  }
  await expect(ratings.getByRole('radio', { name: 'Frontend' })).toBeChecked();
  await ratings.getByRole('button', { name: 'Continue' }).tap();
  await expect(ratings.locator('[aria-current=step]')).toHaveText('Step 2 of 6');
  await ratings.close();

  const page = await openDelivered(context, 'U0000002', 'Take survey');
  const step = page.locator('[aria-current=step]');
  const next = page.getByRole('button', { name: 'Continue' });
  const alert = page.getByRole('alert');
  const capture = (name: string) => page.screenshot({ path: info.outputPath(`${name}-390.png`) });
  await expect(step).toHaveText('Step 2 of 6');
  await expect(page.getByText(/Back discards/)).toBeVisible();
  await page.locator('label:has(input[name=vote])').first().tap();
  await page.getByRole('textbox').fill('A Vote from the simulator.');
  await next.tap();

  await expect(step).toHaveText('Step 3 of 6');
  await expect(page.getByText('Choose N/A for items that don’t apply to you.')).toHaveCount(1);
  const csat = page.locator('label:has(input[name="csat:issue_tracker"])');
  await expect(csat.last()).toHaveText('N/A');
  await expect(csat.last().getByRole('radio')).toHaveAccessibleName('N/A — Not applicable');
  const add = page.getByRole('button', { name: 'Add named Comment' });
  const remove = page.getByRole('button', { name: 'Remove Comment' });
  const editor = page.getByRole('textbox');
  const audience = page.getByRole('combobox');
  const confirmation = page.locator('input[name="confirm-comment:issue_tracker"]');
  await expect(page.getByRole('checkbox')).toHaveCount(0);
  await expect(editor).toHaveCount(0);
  await expect(audience).toHaveCount(0);
  await expect(confirmation).toBeDisabled();
  await expect(add).toHaveAccessibleDescription(/which answer made you eligible/);
  await csat.first().tap();
  await add.press('Enter');
  await expect(editor).toBeFocused();
  await editor.fill('Discard this.');
  await remove.tap();
  await expect(add).toBeFocused();
  await expect(confirmation).toBeDisabled();
  await add.tap();
  await expect(editor).toHaveValue('');
  await expect(confirmation).toBeEnabled();
  await editor.fill('A named Comment in the simulator.');
  await audience.selectOption('limited');
  await expect(page.getByText(/Limited Comments are visible/)).toBeVisible();
  await capture('csat');

  // A stale client submits the Comment without the opt-in. The server
  // must require a deliberate action again, preserving the editor contents.
  await page.route('**/survey/*/csat', async route => {
    const data = new URLSearchParams(route.request().postData()!);
    data.delete('confirm-comment:issue_tracker');
    await route.continue({ postData: data.toString() });
  }, { times: 1 });
  await next.tap();
  await expect(alert).toContainText('Confirm');
  await expect(editor).toHaveValue('A named Comment in the simulator.');
  await expect(audience).toHaveValue('limited');
  await expect(confirmation).toBeDisabled();
  await page.getByRole('button', { name: 'Confirm named Comment' }).tap();
  await next.tap();
  await expect(step).toHaveText('Step 4 of 6');
  await page.getByRole('link', { name: 'Back' }).tap();
  await expect(editor).toHaveValue('A named Comment in the simulator.');
  await expect(audience).toHaveValue('limited');
  await expect(confirmation).toBeEnabled();
  await next.tap();
  await expect(step).toHaveText('Step 4 of 6');
  const splits = page.locator('fieldset');
  for (const question of (await splits.all()).slice(1)) {
    await question.getByText('Not applicable', { exact: true }).tap();
  }
  const first = splits.first().getByRole('spinbutton').first();
  await first.fill('99');
  await expect(splits.first().getByText('1% remaining')).toBeVisible();
  await next.tap();
  await expect(alert).toContainText('total 100%');
  await expect(first).toHaveValue('99');
  await capture('allocation');
  await first.fill('100');
  await expect(splits.first().getByText('0% remaining')).toBeVisible();
  await next.tap();

  for (const number of [5, 6]) {
    await expect(step).toHaveText(`Step ${number} of 6`);
    for (const question of await page.locator('fieldset').all()) {
      await question.locator('label').first().tap();
    }
    await page.getByRole('button', { name: number === 5 ? 'Continue' : 'Finish survey' }).tap();
  }
  await expect(page.getByText('Your Response was recorded.')).toBeVisible();
  await capture('done');
  await page.getByRole('link', { name: 'Go to OpenDX' }).tap();
  await expect(page.getByRole('heading', { name: 'Overview', exact: true })).toBeVisible();
  await expect(page.locator('a[href="/survey"]')).toHaveCount(0);
  const receipt = await openDelivered(context, 'U0000002', 'Take survey');
  await expect(receipt.getByText('Your Response was recorded.')).toBeVisible();
  await expect(receipt.locator('form')).toHaveCount(0);
});
