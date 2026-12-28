import { expect, test, type Locator, type Page } from '@playwright/test';
import { openDelivered, signInWithSlack } from './simulator';

async function fitsViewport(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
}

async function appearance(label: Locator) {
  return label.evaluate((node) => getComputedStyle(node).backgroundColor);
}

for (const viewport of [{ width: 320, height: 640 }, { width: 390, height: 844 }, { width: 1280, height: 900 }]) {
  const mobile = viewport.width < 768;
  test.describe(`${viewport.width}px`, () => {
    test.use({ viewport, hasTouch: mobile, isMobile: mobile });

    test('survey selection, navigation and Heatmap', async ({ context, page: console }, info) => {
      await console.goto('/');
      await console.getByLabel('Fixture').selectOption('open');
      await console.getByRole('button', { name: 'Reset scenario' }).click();
      await expect(console.locator('[data-fixture]')).toHaveText('open');

      const page = await openDelivered(context, 'U0000002', 'Take survey');
      await signInWithSlack(page, 'Ben Okafor');
      await expect(page.getByText('DX', { exact: true })).toBeVisible();
      const activate = (item: Locator) => mobile ? item.tap() : item.press('Enter');
      const capture = (name: string) => page.screenshot({ path: info.outputPath(`${name}-${viewport.width}.png`) });
      const step = page.locator('[aria-current="step"]');
      await expect(step).toHaveText('Step 1 of 5');
      await fitsViewport(page);

      const questions = page.locator('fieldset');
      const options = questions.first().getByRole('radio');
      const labels = questions.first().locator('label');
      const initial = await appearance(labels.nth(1));
      await expect(page.getByText("Choose N/A if you don’t know or the question doesn’t apply to you.")).toHaveCount(1);
      await expect(labels.last()).toHaveText('N/A');
      await expect(options.last()).toHaveAccessibleName(/I don't know \/ Not applicable/);
      await expect(options.last()).toHaveValue('0');
      const rows = await labels.evaluateAll(nodes => new Set(nodes.map(node => node.getBoundingClientRect().top)).size);
      expect(rows).toBe(mobile ? 2 : 1);
      if (!mobile) {
        const first = (await labels.first().boundingBox())!;
        expect((await labels.nth(1).boundingBox())!.x).toBeCloseTo(first.x + first.width, 0);
      }
      expect(await page.locator('fieldset label').evaluateAll((nodes) =>
        nodes.every((node) => node.getBoundingClientRect().height >= 44 && node.getBoundingClientRect().width >= 44),
      )).toBe(true);
      if (mobile) {
        await labels.nth(1).tap();
      } else {
        await page.keyboard.press('Tab'); // Brand
        await page.keyboard.press('Tab');
        await expect(options.first()).toBeFocused();
        await page.keyboard.press('ArrowRight');
        await expect(options.nth(1)).toBeFocused();
        await expect(labels.nth(1)).toHaveCSS('outline-style', 'solid');
      }
      await expect(options.nth(1)).toBeChecked();
      expect(await appearance(labels.nth(1))).not.toBe(initial);
      await expect(labels.nth(1)).toHaveCSS('color', 'rgb(255, 255, 255)');
      await capture('survey');

      for (const question of (await questions.all()).slice(1)) {
        const first = question.locator('label').first();
        if (mobile) await first.tap();
        else await first.getByRole('radio').press('Space');
      }
      const excluded = questions.nth(1).getByRole('radio').last();
      if (mobile) await excluded.tap();
      else await excluded.press('Space');
      await expect(excluded).toBeChecked();
      await activate(page.getByRole('button', { name: 'Continue' }));
      await expect(step).toHaveText('Step 2 of 5');
      await fitsViewport(page);
      await activate(page.getByRole('link', { name: 'Back' }));
      await expect(step).toHaveText('Step 1 of 5');
      await expect(options.nth(1)).toBeChecked();
      expect(await appearance(labels.nth(1))).not.toBe(initial);

      await expect(excluded).toBeChecked();
      await activate(page.locator('#brand-header a'));
      await expect(page.getByRole('heading', { name: 'Overview', exact: true })).toBeVisible();
      await fitsViewport(page);
      await capture('overview');
      if (mobile) await page.getByRole('button', { name: 'Menu' }).tap();
      const nav = page.getByRole('navigation', { name: 'Main', exact: true });
      await expect(nav.getByRole('link', { name: 'Overview' })).toHaveAttribute('aria-current', 'page');
      await activate(nav.getByRole('link', { name: 'Results', exact: true }));
      await expect(page).toHaveURL(/\/results\/summary$/);
      await fitsViewport(page);
      const snapshot = page.getByLabel('Snapshot', { exact: true });
      const selected = await snapshot.inputValue();
      const tabs = page.getByRole('navigation', { name: 'Results' });
      await activate(tabs.getByRole('link', { name: 'Heatmap' }));
      await expect(snapshot).toHaveValue(selected);
      await expect(tabs.getByRole('link', { name: 'Heatmap' })).toHaveAttribute('aria-current', 'page');
      await fitsViewport(page);

      await page.getByLabel('Data type').selectOption('workflow-average');
      const view = page.getByRole('button', { name: 'View Heatmap' });
      await activate(view);
      const region = page.getByRole('region', { name: 'Heatmap' });
      await expect(region.getByText(/^(Inside|Outside) Optimal range$/).first()).toBeVisible();
      await expect(snapshot).toHaveValue(selected);
      await fitsViewport(page);
      await view.focus();
      await page.keyboard.press('Tab');
      await expect(page.getByRole('link', { name: 'Download CSV' })).toBeFocused();
      await page.keyboard.press('Tab');
      await expect(region).toBeFocused();
      await expect(region).toHaveCSS('outline-style', 'solid');
      const row = region.getByRole('rowheader').first();
      const left = (await row.boundingBox())!.x;
      const width = (await row.boundingBox())!.width;
      expect(width).toBeGreaterThanOrEqual(120);
      expect(width).toBeLessThanOrEqual(viewport.width * 0.4 + 1);
      if (!mobile) await capture('heatmap');
      await page.keyboard.press('ArrowRight');
      await expect.poll(() => region.evaluate((node) => node.scrollLeft)).toBeGreaterThan(0);
      if (mobile) {
        // Put the first Workflow next to the frozen Team column.
        await region.evaluate((table) => {
          table.scrollIntoView({ block: 'center' });
          const cell = table.querySelector('[data-heatmap-column]')!;
          const heading = table.querySelector('th')!;
          table.scrollLeft += cell.getBoundingClientRect().left - heading.getBoundingClientRect().right;
        });
      }
      expect((await row.boundingBox())!.x).toBeCloseTo(left, 0);
      if (mobile) await capture('heatmap');
      await fitsViewport(page);
    });
  });
}
