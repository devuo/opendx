import { expect, test, type Page } from '@playwright/test';
import { openDelivered, signInWithSlack } from './simulator';

async function audit(page: Page) {
  await page.addScriptTag({ path: require.resolve('axe-core/axe.min.js') });
  const violations = await page.evaluate(async () => {
    const { violations } = await (window as Window & { axe: typeof import('axe-core') }).axe.run(document, {
      runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'] },
    });
    return violations.map(({ id, nodes }) => ({ id, targets: nodes.map(n => n.target) }));
  });
  expect.soft(violations, new URL(page.url()).pathname).toEqual([]);
}

test('accessible survey, navigation and published results', async ({ context, page: console }) => {
  await console.goto('/');
  await console.getByLabel('Fixture').selectOption('open');
  await console.getByRole('button', { name: 'Reset scenario' }).click();
  await expect(console.locator('[data-fixture]')).toHaveText('open');

  const page = await openDelivered(context, 'U0000001', 'Take survey');
  await audit(page);
  await signInWithSlack(page, 'Ada Moreno');
  const group = page.getByRole('group').first();
  await expect(group).toHaveAccessibleName(/.+/);
  const na = group.getByRole('radio', { name: /N\/A.*Not applicable/ });
  await na.press('Space');
  await expect(na).toBeChecked();
  await audit(page);
  for (const path of ['/', '/admin/people', '/settings/snapshot', '/results/summary', '/results', '/results/workflows', '/results/csat']) {
    await page.goto(new URL(path, page.url()).href);
    await audit(page);
    if (['/results', '/results/workflows', '/results/csat'].includes(path)) {
      const first = page.locator('tbody th a').first();
      await page.mouse.move(0, 0);
      await expect.soft(first).toHaveCSS('text-decoration-line', 'none', { timeout: 500 });
      await first.hover();
      await expect(first).toHaveCSS('text-decoration-line', 'underline');
      await page.mouse.move(0, 0);
      await page.keyboard.press('Tab');
      await first.focus();
      await expect(first).toHaveCSS('text-decoration-line', 'underline');
      await expect(first).toHaveCSS('outline-style', 'solid');
    }
  }

  await page.setViewportSize({ width: 320, height: 720 });
  await page.goto(new URL('/results/allocation', page.url()).href);
  await audit(page);
  const teams = page.getByRole('region', { name: /^Split by Team for/ }).first();
  await teams.focus();
  await teams.press('ArrowRight');
  await expect.poll(() => teams.evaluate(node => node.scrollLeft)).toBeGreaterThan(0);
});
