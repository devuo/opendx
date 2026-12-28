import { expect, test } from '@playwright/test';
import { openDelivered, signInWithSlack } from './simulator';

test('admin forms fit small screens and retain drafts after validation', async ({ context, page: console }) => {
  await console.goto('/');
  await console.getByLabel('Fixture').selectOption('open');
  await console.getByRole('button', { name: 'Reset scenario' }).click();
  await expect(console.locator('[data-fixture]')).toHaveText('open');

  const page = await openDelivered(context, 'U0000001', 'Take survey');
  await signInWithSlack(page, 'Ada Moreno');
  const go = (path: string) => page.goto(new URL(path, page.url()).href);
  for (const width of [320, 390]) {
    await page.setViewportSize({ width, height: 720 });
    for (const path of ['/admin/teams', '/settings/questions', '/settings/snapshot/nudges', '/settings/snapshot/attributes', '/settings/snapshot']) {
      await go(path);
      if (path.startsWith('/settings/')) {
        const tabs = page.getByRole('navigation', { name: 'Snapshot settings' });
        await expect(tabs.locator('[aria-current=page]')).toHaveAttribute('href', path);
      }
      if (path.endsWith('attributes')) await expect(page.getByRole('textbox', { name: 'Option 1' })).toBeVisible();
      if (path.endsWith('snapshot')) {
        const driver = page.locator('input[name=driver]').first();
        await driver.focus();
        const tip = page.locator('[role=tooltip]').first();
        await expect(tip).toBeVisible();
        await driver.press('Escape');
        await expect(tip).toBeHidden();
      }
      expect(await page.evaluate(() => document.documentElement.scrollWidth), path).toBe(width);
    }
  }

  for (const field of ['begins', 'closes']) {
    const message = page.locator('textarea[name=' + field + ']');
    const original = await message.inputValue();
    await message.fill('');
    await page.getByRole('tab', { name: 'Preview' }).click();
    await expect(message).toBeHidden();
    const save = page.getByRole('button', { name: 'Save messages' });
    if (field === 'begins') await save.click();
    else await save.press('Enter');
    await expect(page.getByRole('tab', { name: 'Write' })).toHaveAttribute('aria-selected', 'true');
    await expect(message).toBeFocused();
    await expect(page.locator('#lifecycle-error')).toBeVisible();
    await message.fill(original);
  }

  await page.locator('input[name=send_date]').fill('2027-01-19');
  await page.locator('select[name=weeks]').selectOption('2');
  await page.getByRole('button', { name: 'Save schedule' }).click();
  await expect(page.locator('#schedule-error')).toBeFocused();
  await expect(page.locator('input[name=send_date]')).toHaveValue('2027-01-19');
  await expect(page.locator('select[name=weeks]')).toHaveValue('2');

  await go('/settings/snapshot/nudges');
  await page.locator('input[name=day]').fill('2027-01-16');
  await page.getByLabel('Default sender').selectOption('U0000001');
  await page.getByLabel('Default message').fill('Review the instructions.');
  await page.getByRole('button', { name: 'Add override' }).click();
  await page.locator('[name=override_team]').selectOption({ label: 'Platform' });
  await page.getByLabel('Override sender').selectOption('U0000002');
  await page.getByLabel('Override message').fill('Platform instructions.');
  await page.getByRole('button', { name: 'Schedule Nudge' }).click();
  await expect(page.locator('#nudge-error')).toBeFocused();
  await expect(page.getByLabel('Default message')).toHaveValue('Review the instructions.');
  await expect(page.getByLabel('Override message')).toHaveValue('Platform instructions.');
  await expect(page.getByLabel('Override sender')).toHaveValue('U0000002');
  await page.getByRole('button', { name: 'Remove override' }).click();
  await expect(page.getByLabel('Override message')).toHaveCount(0);
});
