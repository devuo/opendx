import { expect, type BrowserContext, type Page } from '@playwright/test';

// openDelivered clicks the link button in the newest DM a Person received,
// which opens in a new tab the way Slack opens links.
export async function openDelivered(context: BrowserContext, recipient: string, label: string): Promise<Page> {
  const console = await context.newPage();
  await console.goto('/');
  const link = console.locator(`[data-dm][data-recipient="${recipient}"]`).getByRole('link', { name: label }).first();
  const [tab] = await Promise.all([context.waitForEvent('page'), link.click()]);
  await tab.waitForLoadState();
  await console.close();
  return tab;
}

// signInWithSlack goes through opendx's Sign in with Slack and the fake
// Slack's account picker.
export async function signInWithSlack(page: Page, name: string) {
  await expect(page).toHaveURL(/\/login\?next=/);
  await chooseSlackIdentity(page, name);
  await expect(page).toHaveURL(/\/(survey|results)\/\d+$/);
}

export async function chooseSlackIdentity(page: Page, name: string) {
  await page.getByRole('link', { name: 'Sign in with Slack' }).click();
  await expect(page.getByRole('heading', { name: 'Sign in to the fake Slack workspace' })).toBeVisible();
  await page.getByRole('button', { name: new RegExp(`^${name} `) }).click();
}
